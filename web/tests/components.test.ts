import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import BotTurnBody from '@/components/chat/BotTurnBody.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import UserInputCard from '@/components/chat/UserInputCard.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import GlobalFilesView from '@/components/global/GlobalFilesView.vue'
import GlobalRoutinesView from '@/components/global/GlobalRoutinesView.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import { setCsrfProvider } from '@/api/client'
import { syncChatLogScrollbarVar } from '@/utils/chatTurn'
import { formatSidebarPreview, formatTaskState } from '@/utils/format'
import type { Bot, SessionInfo } from '@/types'

const sampleBot: Bot = {
  id: 'b1',
  name: '研究助手',
  role: '整理公开网页',
  pinned: false,
  queued: 0,
  appearance: { color: 'mint', shape: 'round', style: 'volume', eyes: 'happy', followState: true },
}

const sampleSession: SessionInfo = {
  csrf: 'token-123',
  settings: true,
  password_minimum: 14,
  chat: true,
  chat_open: true,
  x_account_id: '',
  github_login: false,
  workspace_patches: false,
  desktop_editor: false,
  browser_login_url: '',
}

describe('Vue components', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    vi.unstubAllGlobals()
  })

  it('renders BotAvatar with mapped task motion and SVG markup', () => {
    const wrapper = mount(BotAvatar, {
      props: {
        id: 'b2',
        appearance: sampleBot.appearance,
        state: 'running',
      },
    })

    const root = wrapper.find('.bot-avatar')
    expect(root.attributes('data-state')).toBe('working')
    expect(root.attributes('data-color')).toBe('mint')
    expect(wrapper.find('svg').exists()).toBe(true)
  })

  it('renders ChatPanel empty state and emits send on suggestion + submit', async () => {
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBot,
        draft: '',
        conversation: { id: 'b1', turns: [] },
        session: sampleSession,
        taskState: formatTaskState,
      },
    })

    expect(wrapper.text()).toContain('新对话')
    expect(wrapper.find('textarea#chat-message').attributes('maxlength')).toBeUndefined()
    expect(wrapper.text()).not.toContain('字上限')
    await wrapper.find('.suggestions button').trigger('click')
    expect(wrapper.emitted('update:draft')?.[0]?.[0]).toContain('起草')

    await wrapper.setProps({ draft: '字'.repeat(2500) })
    await wrapper.find('form.chat-compose').trigger('submit')
    expect(wrapper.emitted('send')).toHaveLength(1)
  })

  it('loads WorkspaceFiles directory entries and previews text files cleanly', async () => {
    setCsrfProvider(() => 'csrf-abc')
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/files/text?')) {
        return new Response(
          JSON.stringify({ content: '# Heading\n\nBody text', version: 'v1' }),
          { status: 200 },
        )
      }
      return new Response(
        JSON.stringify([
          { name: 'docs', path: 'docs', directory: true },
          { name: 'report.md', path: 'report.md', directory: false, size: 1200 },
        ]),
        { status: 200 },
      )
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(WorkspaceFiles, {
      props: {
        bot: sampleBot,
        active: true,
        drafts: {},
      },
    })

    await flushPromises()
    expect(wrapper.text()).toContain('docs')
    expect(wrapper.text()).toContain('report.md')

    await wrapper.find('button.file-name').trigger('click')
    await flushPromises()
    expect(wrapper.find('.document-content').text()).toContain('Heading')
    expect(wrapper.find('.document-content').text()).toContain('Body text')
  })

  it('renders BotSidebar without any legacy 3-task capacity limit block', () => {
    const noop = (): void => {}
    const wrapper = mount(BotSidebar, {
      props: {
        bots: [sampleBot],
        filteredBots: [sampleBot],
        activeBot: 'b1',
        search: '',
        isNarrow: false,
        view: 'dashboard',
        locking: false,
        status: '已连接',
        syncError: '',
        updated: '08:40',
        getMenuItems: () => [],
        onMenuOpen: noop,
        onMenuKeyboard: noop,
        onMenuPressStart: noop,
        onMenuMove: noop,
        onMenuCancel: noop,
        onMenuClick: () => true,
      },
    })

    expect(wrapper.find('.capacity-block').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('后台任务')
    expect(wrapper.text()).not.toContain('/ 3')
    expect(wrapper.find('.sidebar-trash-btn').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('回收站')
    expect(wrapper.find('.sidebar-foot').text()).toContain('本机工作区')
  })

  it('renders stacked conversational progress bubbles without legacy process or claim copy', () => {
    const completed = mount(BotTurnBody, {
      props: {
        state: 'succeeded',
        message: '已领取，等待模型判断如何处理',
        notices: ['好，职业我填「软件工程师」，先帮你报名。', '报名已经成功了，我先核对领券结果。'],
        reply: '新号已经报名成功，结论已整理好。',
      },
    })

    expect(completed.text()).not.toContain('执行过程')
    expect(completed.text()).not.toContain('已领取')
    expect(completed.find('.bot-notice').exists()).toBe(false)
    expect(completed.find('.bot-live-status').exists()).toBe(false)

    const progressBubbles = completed.findAll('.assistant-progress-list .bot-progress-bubble')
    expect(progressBubbles).toHaveLength(2)
    expect(progressBubbles[0]?.text()).toContain('软件工程师')
    expect(progressBubbles[1]?.text()).toContain('核对领券结果')

    const finalReplies = completed.findAll('.chat-bubble.reply')
    expect(finalReplies).toHaveLength(1)
    expect(finalReplies[0]?.text()).toContain('新号已经报名成功')

    const running = mount(BotTurnBody, {
      props: {
        state: 'running',
        message: '已领取，等待模型判断如何处理',
        notices: ['我正在核对账号状态'],
        canStop: true,
      },
    })

    expect(running.find('.bot-notice .chat-bubble.reply').text()).toBe('我正在核对账号状态')
    expect(running.find('.bot-live-status').text()).toContain('正在处理中')
    expect(running.find('.bot-live-status').text()).not.toContain('已领取')
  })

  it('submits UserInputCard option + masked password fields and renders redacted receipt', async () => {
    setCsrfProvider(() => 'csrf-xyz')
    const submittedPayloads: unknown[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
        submittedPayloads.push(JSON.parse(String(init?.body)))
        return new Response(JSON.stringify({ id: 't1', state: 'running', version: 4 }), {
          status: 200,
        })
      }),
    )

    const wrapper = mount(UserInputCard, {
      props: {
        taskId: 't1',
        taskVersion: 3,
        prompt: {
          prompt_id: 'p-1',
          title: '选择登录方式并填写口令',
          allow_custom: true,
          options: [
            { id: 'A', label: '使用账号密码' },
            { id: 'B', label: '使用访问令牌' },
          ],
          fields: [
            { name: 'username', label: '账号', type: 'text', required: true },
            { name: 'password', label: '密码', type: 'password', required: true },
          ],
        },
      },
    })

    await wrapper.find('.user-input-option').trigger('click')
    expect(wrapper.find('.user-input-option.selected').text()).toContain('使用账号密码')

    await wrapper.find('#input-p-1-username').setValue('alice')
    const pwInput = wrapper.find('#input-p-1-password')
    expect(pwInput.attributes('type')).toBe('password')
    await wrapper.find('.input-visibility-btn').trigger('click')
    expect(pwInput.attributes('type')).toBe('text')
    await pwInput.setValue('my-secret-pw')

    await wrapper.find('.user-input-actions button.accent').trigger('click')
    await flushPromises()

    expect(submittedPayloads).toEqual([
      {
        version: 3,
        prompt_id: 'p-1',
        skipped: false,
        selected_options: ['A'],
        custom_text: '',
        values: { username: 'alice', password: 'my-secret-pw' },
      },
    ])
    expect(wrapper.emitted('submitted')).toHaveLength(1)
  })

  it('GlobalRoutinesView and GlobalFilesView aggregate items across all active bots', async () => {
    const secondBot: Bot = {
      id: 'b2',
      name: '文件归档 Bot',
      role: '整理文件',
      pinned: false,
      queued: 0,
      appearance: { color: 'blue', shape: 'square', style: 'volume', eyes: 'natural', followState: true },
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.endsWith('/api/routines')) {
          return new Response(
            JSON.stringify([
              { id: 'r1', bot_id: 'b1', name: '早报巡检', goal: '生成日报', at: '09:00', zone: 'Asia/Shanghai', enabled: true },
              { id: 'r2', bot_id: 'b2', name: '夜盘归档', goal: '整理报表', at: '22:00', zone: 'Asia/Shanghai', enabled: false },
            ]),
            { status: 200 },
          )
        }
        if (url.endsWith('/api/all-files')) {
          return new Response(
            JSON.stringify([
              {
                id: 'chat-img:1',
                name: 'wireframe.png',
                size: 20480,
                kind: 'image',
                width: 640,
                height: 480,
                created_at: '2026-11-24T12:00:00Z',
                preview_url: '/api/chat-images/1',
                download_url: '/api/chat-images/1?download=1',
              },
              {
                id: 'shot:t1',
                name: '网页截图 · example.com.jpg',
                size: 51200,
                kind: 'image',
                width: 1440,
                height: 810,
                created_at: '2026-11-24T11:50:00Z',
                preview_url: '/api/bots/b1/tasks/t1/screenshot',
                download_url: '/api/bots/b1/tasks/t1/screenshot?download=1',
              },
              {
                id: 'ws:b2:reports/q1.csv',
                name: 'q1.csv',
                path: 'reports/q1.csv',
                size: 2048,
                kind: 'file',
                created_at: '2026-11-24T11:00:00Z',
                download_url: '/api/bots/b2/files/download?path=reports%2Fq1.csv',
              },
            ]),
            { status: 200 },
          )
        }
        return new Response('[]', { status: 200 })
      }),
    )

    const routinesWrapper = mount(GlobalRoutinesView, {
      props: { bots: [sampleBot, secondBot], session: sampleSession },
    })
    await flushPromises()
    expect(routinesWrapper.text()).toContain('早报巡检')
    expect(routinesWrapper.text()).toContain('夜盘归档')
    expect(routinesWrapper.text()).toContain('共 2 个例程 · 1 个运行中')

    // Filter to second bot only
    const botTabs = routinesWrapper.findAll('.global-filter-pill')
    await botTabs[2].trigger('click')
    expect(routinesWrapper.text()).not.toContain('早报巡检')
    expect(routinesWrapper.text()).toContain('夜盘归档')
    routinesWrapper.unmount()

    const filesWrapper = mount(GlobalFilesView)
    await flushPromises()
    expect(filesWrapper.text()).toContain('wireframe.png')
    expect(filesWrapper.text()).toContain('网页截图 · example.com.jpg')
    expect(filesWrapper.text()).toContain('reports/q1.csv')
    expect(filesWrapper.find('.global-masonry-grid').exists()).toBe(true)
    expect(filesWrapper.findAll('.global-masonry-item')).toHaveLength(3)
    expect(filesWrapper.text()).not.toContain('研究助手')
    expect(filesWrapper.text()).not.toContain('文件归档 Bot')

    const kindTabs = filesWrapper.findAll('.global-files-tab')
    await kindTabs[1].trigger('click')
    expect(filesWrapper.findAll('.global-masonry-item')).toHaveLength(2)
    expect(filesWrapper.text()).not.toContain('reports/q1.csv')

    await kindTabs[0].trigger('click')
    await filesWrapper.find('button[aria-label="列表视图"]').trigger('click')
    expect(filesWrapper.find('.global-files-card').exists()).toBe(true)
    expect(filesWrapper.findAll('.global-file-row')).toHaveLength(3)
    filesWrapper.unmount()
  })

  it('DarkSelect opens custom dark menu with groups, picks option, and forwards keyboard/native updates', async () => {
    const wrapper = mount(DarkSelect, {
      props: {
        id: 'test-model-sel',
        modelValue: '',
        variant: 'pill',
        options: [
          { value: '', label: '默认 · OpenAI · gpt-4.1', triggerLabel: '默认 · gpt-4.1' },
          { value: 'p1\0gpt-5.4', label: 'gpt-5.4', group: 'OpenAI' },
          { value: 'p2\0deepseek-chat', label: 'deepseek-chat', group: 'DeepSeek' },
        ],
      },
      attachTo: document.body,
    })

    const trigger = wrapper.find('.dark-select-trigger')
    expect(trigger.text()).toBe('默认 · gpt-4.1')
    expect(wrapper.find('.dark-select-native').attributes('aria-hidden')).toBe('true')
    expect(wrapper.find('.dark-select-native').attributes('tabindex')).toBe('-1')
    expect(wrapper.find('.dark-select-menu').exists()).toBe(false)

    // Keyboard Enter opens menu and ArrowDown tracks aria-activedescendant
    await trigger.trigger('keydown', { key: 'Enter' })
    expect(wrapper.find('.dark-select-menu').exists()).toBe(true)
    expect(wrapper.findAll('[role="group"]').map((g) => g.attributes('aria-label'))).toEqual(['OpenAI', 'DeepSeek'])
    expect(wrapper.find('.dark-select-option.selected').text()).toContain('默认 · OpenAI · gpt-4.1')
    const initialActiveId = trigger.attributes('aria-activedescendant')
    expect(initialActiveId).toBeTruthy()
    await trigger.trigger('keydown', { key: 'ArrowDown' })
    expect(trigger.attributes('aria-activedescendant')).not.toBe(initialActiveId)
    await trigger.trigger('keydown', { key: 'Escape' })
    expect(wrapper.find('.dark-select-menu').exists()).toBe(false)

    await trigger.trigger('click')
    expect(wrapper.find('.dark-select-menu').exists()).toBe(true)
    expect(wrapper.findAll('.dark-select-group').map((g) => g.text())).toEqual(['OpenAI', 'DeepSeek'])

    await wrapper.findAll('.dark-select-option')[1]!.trigger('click')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual(['p1\0gpt-5.4'])
    expect(wrapper.emitted('change')?.[0]).toEqual(['p1\0gpt-5.4'])
    expect(wrapper.find('.dark-select-menu').exists()).toBe(false)
    wrapper.unmount()
  })

  it('cleans raw markdown fences and links in sidebar previews', () => {
    expect(formatSidebarPreview('```ts\nfunction hello(): string {\n```')).toBe('function hello(): string {')
    expect(formatSidebarPreview('``` ts\nfunction hello(): string {')).toBe('function hello(): string {')
    expect(formatSidebarPreview('已写好[小作文](sandbox:/a.md)，**请查收**')).toBe('已写好小作文，请查收')
    expect(formatSidebarPreview('```ts\n```')).toBe('')
  })

  it('syncs chat-log scrollbar width CSS variable and ignores hidden containers', () => {
    const el = document.createElement('div')
    let offsetWidth = 900
    let clientWidth = 890
    Object.defineProperty(el, 'offsetWidth', { get: () => offsetWidth })
    Object.defineProperty(el, 'clientWidth', { get: () => clientWidth })

    syncChatLogScrollbarVar(el)
    expect(el.style.getPropertyValue('--chat-scrollbar-width')).toBe('10px')

    // Hidden container (offsetWidth === 0) preserves previously measured scrollbar width
    offsetWidth = 0
    clientWidth = 0
    syncChatLogScrollbarVar(el)
    expect(el.style.getPropertyValue('--chat-scrollbar-width')).toBe('10px')

    // Overlay scrollbar updates to 0px
    offsetWidth = 900
    clientWidth = 900
    syncChatLogScrollbarVar(el)
    expect(el.style.getPropertyValue('--chat-scrollbar-width')).toBe('0px')
  })

  it('renders sandbox download markdown links inside BotTurnBody as clickable attachment downloads', () => {
    const wrapper = mount(BotTurnBody, {
      props: {
        state: 'succeeded',
        botId: 'b3',
        taskId: 'task-1080p',
        attachments: [{ name: 'image_1080p.png' }],
        reply:
          '已转换为 1920×1080 PNG。\n\n[下载 1080p 图片](sandbox:/D:/FallingPoject/BotHub/data/ui-dev-preview/bots/b3/workspace/image_1080p.png)',
      },
    })

    const link = wrapper.find('.chat-bubble.reply a.markdown-download-link')
    expect(link.exists()).toBe(true)
    expect(link.text()).toBe('下载 1080p 图片')
    expect(link.attributes('href')).toBe('/api/bots/b3/tasks/task-1080p/attachment')
    expect(link.attributes('download')).toBe('image_1080p.png')
    expect(link.attributes('target')).toBeUndefined()
  })
})
