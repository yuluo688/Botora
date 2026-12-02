import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import BotPreferences from '@/components/bot/BotPreferences.vue'
import BotRoutines from '@/components/bot/BotRoutines.vue'
import BotTurnBody from '@/components/chat/BotTurnBody.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import UserInputCard from '@/components/chat/UserInputCard.vue'
import DarkSelect from '@/components/common/DarkSelect.vue'
import GlobalFilesView from '@/components/global/GlobalFilesView.vue'
import GlobalRoutinesView from '@/components/global/GlobalRoutinesView.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import MobileNav from '@/components/layout/MobileNav.vue'
import TaskDetail from '@/components/task/TaskDetail.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import { setCsrfProvider } from '@/api/client'
import { syncChatLogScrollbarVar } from '@/utils/chatTurn'
import { formatSidebarPreview, formatTaskState } from '@/utils/format'
import type { Bot, Routine, SessionInfo, Task, TaskDetail as TaskDetailData } from '@/types'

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
  password_minimum: 8,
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

  it('renders ChatPanel empty state and emits send from the composer', async () => {
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBot,
        draft: '',
        conversation: { id: 'b1', turns: [] },
        session: sampleSession,
        taskState: formatTaskState,
      },
    })

    expect(wrapper.text()).toContain('研究助手')
    const composer = wrapper.get('textarea#chat-message')
    expect(composer.attributes('maxlength')).toBeUndefined()
    expect(wrapper.text()).not.toContain('字上限')

    const draft = '字'.repeat(2500)
    await composer.setValue(draft)
    expect(wrapper.emitted('update:draft')?.[0]?.[0]).toBe(draft)
    await wrapper.setProps({ draft })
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

  function mountBotSidebar(bots: Bot[] = [sampleBot]) {
    const noop = (): void => {}
    return mount(BotSidebar, {
      props: {
        bots,
        filteredBots: bots,
        activeBot: 'b1',
        search: '',
        globalPage: 'chat',
        canManageSettings: true,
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
  }

  it('renders BotSidebar without any legacy 3-task capacity limit block', () => {
    const wrapper = mountBotSidebar()

    expect(wrapper.find('.capacity-block').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('后台任务')
    expect(wrapper.text()).not.toContain('/ 3')
    expect(wrapper.find('.sidebar-trash-btn').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('回收站')
    expect(wrapper.find('.sidebar-foot').text()).toContain('管理员')
    expect(wrapper.find('.global-rail [aria-current="page"]').text()).toBe('对话')
  })

  it('renders only root tabs (列表/用量/设置) in MobileNav and highlights the active page tab', async () => {
    const wrapper = mount(MobileNav, {
      props: {
        mobilePane: 'list',
        view: 'dashboard',
        session: sampleSession,
        globalPage: 'settings',
      },
    })

    const labels = wrapper.findAll('button').map((b) => b.text().trim())
    expect(labels).toEqual(['列表', '用量', '设置'])
    expect(wrapper.get('button[aria-label="应用设置"]').attributes('aria-current')).toBe('page')
    expect(wrapper.findAll('button[aria-current="page"]')).toHaveLength(1)

    await wrapper.setProps({ globalPage: 'usage' })
    expect(wrapper.get('button[aria-label="Token 用量"]').attributes('aria-current')).toBe('page')
    expect(wrapper.findAll('button[aria-current="page"]')).toHaveLength(1)

    await wrapper.setProps({ globalPage: 'chat', mobilePane: 'list' })
    expect(wrapper.get('button:first-child').attributes('aria-current')).toBe('page')
    expect(wrapper.get('button[aria-label="应用设置"]').attributes('aria-current')).toBeUndefined()

    await wrapper.setProps({ globalPage: 'chat', mobilePane: 'chat' })
    expect(wrapper.findAll('button[aria-current="page"]')).toHaveLength(0)
  })

  it('keeps activity visible for pinned Bots and updates it with task and queue changes', async () => {
    const task: Task = {
      id: 't1',
      bot_id: sampleBot.id,
      goal: '',
      kind: 'chat',
      state: 'running',
      version: 1,
      message: '',
      created_at: '',
      updated_at: '',
    }
    const bot: Bot = { ...sampleBot, pinned: true, queued: 2, task }
    const wrapper = mountBotSidebar([bot])

    expect(wrapper.get('.bot-activity-badge').text()).toBe('工作中')
    expect(wrapper.get('.bot-activity-badge').attributes('data-state')).toBe('running')
    expect(wrapper.find('.bot-pin').exists()).toBe(true)
    expect(wrapper.get('.bot-snippet').text()).toBe(`2 排队 · ${bot.role}`)

    await wrapper.setProps({ filteredBots: [{ ...bot, task: { ...task, state: 'waiting_user' } }] })
    expect(wrapper.get('.bot-activity-badge').text()).toBe('等待人工')

    const completedBot: Bot = { ...bot, task: { ...task, state: 'succeeded' } }
    await wrapper.setProps({ filteredBots: [completedBot] })
    expect(wrapper.get('.bot-activity-badge').text()).toBe('排队中')

    await wrapper.setProps({ filteredBots: [{ ...completedBot, queued: 0 }] })
    expect(wrapper.find('.bot-activity-badge').exists()).toBe(false)
    expect(wrapper.find('.bot-pin').exists()).toBe(true)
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
    expect(running.find('.bot-live-status').text()).toContain('等待任务报告进度')
    expect(running.find('.bot-live-status').text()).not.toContain('已领取')
  })

  it('keeps the terminal failure reason beside a partial reply', async () => {
    const failure = '模型接口等待上游响应超时（HTTP 524）'
    const wrapper = mount(BotTurnBody, {
      props: { state: 'failed', reply: '已创建工作目录。', message: failure },
    })

    expect(wrapper.get('.chat-bubble.reply').text()).toBe('已创建工作目录。')
    expect(wrapper.get('.bot-terminal-note').text()).toBe(failure)
    await wrapper.setProps({ reply: failure })
    expect(wrapper.find('.bot-terminal-note').exists()).toBe(false)
    await wrapper.setProps({ message: '' })
    expect(wrapper.get('.bot-terminal-note').text()).toBe('任务失败，未记录具体原因。')
  })

  it('shows the latest running step and precise timestamps in task details', async () => {
    const wait = '正在等待模型接口返回 HTTP 响应（已等待 15 秒）'
    const failure = '模型接口等待上游响应超时（HTTP 524）'
    const task: TaskDetailData = {
      id: 't1',
      bot_id: 'b1',
      goal: '在工作区编写页面',
      state: 'running',
      version: 1,
      message: '正在思考',
      created_at: '2026-11-29T05:30:06Z',
      updated_at: '2026-11-29T05:30:06Z',
      kind: 'chat',
      allowed_actions: ['cancel'],
      recent_events: [
        { id: 1, task_id: 't1', type: 'thinking', message: wait, time: '2026-11-29T05:30:21Z' },
        { id: 2, task_id: 't1', type: 'assistant_notice', message: '已准备好目录。', time: '2026-11-29T05:30:24Z' },
      ],
    }
    const wrapper = mount(TaskDetail, {
      props: { task, bots: [], session: sampleSession, locking: false, message: '' },
    })

    expect(wrapper.get('.detail [role="status"]').text()).toBe(wait)
    expect(wrapper.findAll('.events time').map((event) => event.text())).toEqual([
      expect.stringMatching(/^\d{2}:\d{2}:24$/),
      expect.stringMatching(/^\d{2}:\d{2}:21$/),
    ])
    const toolError = '宿主机命令执行失败，退出码为 1。'
    const events = [
      ...task.recent_events,
      { id: 3, task_id: 't1', type: 'tool_error', message: toolError, time: '2026-11-29T05:30:27Z' },
      { id: 4, task_id: 't1', type: 'assistant_notice', message: '我将检查原因。', time: '2026-11-29T05:30:30Z' },
    ]
    await wrapper.setProps({ task: { ...task, recent_events: events } })
    expect(wrapper.get('.detail [role="status"]').text()).toBe(toolError)
    const next = { id: 5, task_id: 't1', type: 'thinking', message: wait, time: '2026-11-29T05:30:45Z' }
    await wrapper.setProps({ task: { ...task, recent_events: [...events, next] } })
    expect(wrapper.get('.detail [role="status"]').text()).toBe(wait)
    await wrapper.setProps({ task: { ...task, state: 'failed', message: failure, allowed_actions: [] } })
    expect(wrapper.get('.detail p').text()).toBe(failure)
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

  it('directs users to Bot chat without offering manual routine creation', async () => {
    const fetchMock = vi.fn(async () => Response.json([]))
    vi.stubGlobal('fetch', fetchMock)
    const global = mount(GlobalRoutinesView, { props: { bots: [sampleBot] } })
    const perBot = mount(BotRoutines, { props: { bot: sampleBot } })
    await flushPromises()
    expect(global.text()).toContain('在 Bot 对话中说明要做的事和触发时间')
    expect(perBot.text()).toContain('在此 Bot 的对话中说明任务和触发时间')
    expect(global.find('form, .routine-create').exists()).toBe(false)
    expect(perBot.find('form, .routine-panel .section-header button').exists()).toBe(false)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    global.unmount()
    perBot.unmount()
  })

  it('refreshes a Bot-created reminder and opens its execution result', async () => {
    let items: Routine[] = []
    const fetchMock = vi.fn(async (url: string) => Response.json(url.endsWith('/runs') ? [{
      task_id: 'task-1', scheduled_at: 1796000000, attempts: 2, state: 'failed', message: '检查失败', updated_at: '2026-11-29T00:00:00Z',
    }] : items))
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(GlobalRoutinesView, { props: { bots: [sampleBot], revision: 0 } })
    await flushPromises()

    const runAt = Math.floor(Date.now() / 1000) + 30
    const item: Routine = {
      id: 'r1', bot_id: 'b1', name: '提醒我', goal: '任务完毕', site: '',
      kind: 'reminder', schedule: 'once', run_at: runAt, enabled: true, next_at: runAt,
    }
    items = [item]
    await wrapper.setProps({ revision: 1 })
    await flushPromises()
    expect(wrapper.get('.global-routine-card').text()).toContain('已启用')
    expect(wrapper.get('.global-routine-card').text()).toContain('任务完毕')

    items = [{ ...item, enabled: false, next_at: 0, run_at: runAt - 60, last_task: 'task-1' }]
    await wrapper.setProps({ revision: 2 })
    await flushPromises()
    const card = wrapper.get('.global-routine-card')
    expect(card.text()).toContain('已触发')
    expect(card.text()).not.toContain('启用')
    await card.get('.text-button').trigger('click')
    expect(wrapper.emitted('task')).toEqual([[{ id: 'task-1', bot_id: 'b1' }]])
    await card.get('[aria-label="执行历史"]').trigger('click')
    await flushPromises()
    expect(fetchMock.mock.calls.map(([url]) => url)).toContain('/api/bots/b1/routines/r1/runs')
    const history = document.querySelector<HTMLDialogElement>('.routine-history')!
    expect(history.textContent).toContain('第 2 次尝试')
    expect(history.textContent).toContain('检查失败')
    history.querySelector<HTMLButtonElement>('li button')?.click()
    expect(wrapper.emitted('task')).toEqual([[{ id: 'task-1', bot_id: 'b1' }], [{ id: 'task-1', bot_id: 'b1' }]])
    wrapper.unmount()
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
        if (url.includes('/api/all-files')) {
          const source = url.endsWith('?source_bot=b2')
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
            ].filter((item) => !source || item.id.startsWith('ws:b2:'))),
            { status: 200 },
          )
        }
        return new Response('[]', { status: 200 })
      }),
    )

    const routinesWrapper = mount(GlobalRoutinesView, {
      props: { bots: [sampleBot, secondBot] },
    })
    await flushPromises()
    expect(routinesWrapper.text()).toContain('早报巡检')
    expect(routinesWrapper.text()).toContain('夜盘归档')
    expect(routinesWrapper.findAll('.global-routine-card')).toHaveLength(2)
    expect(routinesWrapper.findAll('.global-routine-status [data-state="succeeded"]')).toHaveLength(1)

    // Filter to second bot only
    const botTabs = routinesWrapper.findAll('.global-filter-pill')
    await botTabs[2].trigger('click')
    expect(routinesWrapper.text()).not.toContain('早报巡检')
    expect(routinesWrapper.text()).toContain('夜盘归档')
    routinesWrapper.unmount()

    const filesWrapper = mount(GlobalFilesView, { props: { bots: [sampleBot, secondBot] } })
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

    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    const mobileFiles = mount(GlobalFilesView, { props: { bots: [sampleBot, secondBot] } })
    await flushPromises()
    expect(mobileFiles.findAll('.global-file-row')).toHaveLength(3)
    expect(mobileFiles.find('.view-mode-switch').exists()).toBe(false)
    expect(mobileFiles.findAll('.global-files-rows :is(button, a)')).toHaveLength(3)
    await mobileFiles.get('button[aria-label="预览 wireframe.png"]').trigger('click')
    expect(document.body.querySelector('.lightbox-stage img')?.getAttribute('src')).toBe('/api/chat-images/1')
    document.body.querySelector<HTMLButtonElement>('.lightbox-close')?.click()
    await flushPromises()
    const sourcePicker = mobileFiles.get('button[aria-label="筛选文件来源"]')
    expect(sourcePicker.text()).toContain('全部 Bot')
    await sourcePicker.trigger('click')
    const options = mobileFiles.findAll('[role="option"]')
    await options[2].trigger('click')
    await flushPromises()
    expect(fetch).toHaveBeenCalledWith('/api/all-files?source_bot=b2', expect.anything())
    expect(mobileFiles.findAll('.global-file-row')).toHaveLength(1)
    const download = mobileFiles.get('a[aria-label="下载 reports/q1.csv"]')
    expect(download.attributes('download')).toBe('q1.csv')
    expect(download.attributes('href')).toBe('/api/bots/b2/files/download?path=reports%2Fq1.csv')
    mobileFiles.unmount()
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

  it('hides the thinking live status once streaming reply text appears', async () => {
    const wrapper = mount(BotTurnBody, {
      props: {
        state: 'running',
        message: '正在思考',
        taskId: 't-stream',
        live: { task_id: 't-stream', text: '   \n' },
      },
    })

    expect(wrapper.find('.chat-bubble.reply').exists()).toBe(false)
    expect(wrapper.get('.bot-live-status').text()).toContain('正在思考')

    await wrapper.setProps({
      live: { task_id: 't-stream', text: '已经开始输出回复正文' },
    })

    expect(wrapper.get('.chat-bubble.reply').text()).toContain('已经开始输出回复正文')
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)

    await wrapper.setProps({
      live: { task_id: 't-stream', tool: 'open_browser_workspace' },
    })

    expect(wrapper.find('.chat-bubble.reply').exists()).toBe(false)
    expect(wrapper.get('.bot-live-status').text()).toContain('正在调用工具 open_browser_workspace')
  })

  it('BotPreferences loads, saves, and deletes Bot long-term memory with confirmation', async () => {
    setCsrfProvider(() => 'csrf-mem')
    let serverMemory = '默认使用中文总结'
    let failDeleteOnce = true

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      if (url === '/api/bots/b1/memory' && method === 'GET') {
        return Response.json({ text: serverMemory })
      }
      if (url === '/api/bots/b1/lessons' && method === 'GET') {
        return Response.json([])
      }
      if (url === '/api/bots/b1/memory' && method === 'PUT') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { text: string }
        serverMemory = body.text.trim()
        return Response.json({ text: serverMemory })
      }
      if (url === '/api/bots/b1/memory' && method === 'DELETE') {
        if (failDeleteOnce) {
          failDeleteOnce = false
          return Response.json({ message: '删除记忆失败' }, { status: 500 })
        }
        serverMemory = ''
        return new Response(null, { status: 204 })
      }
      return new Response('not found', { status: 404 })
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(BotPreferences, {
      props: { bot: sampleBot },
      attachTo: document.body,
    })
    await flushPromises()

    const textarea = wrapper.get<HTMLTextAreaElement>('textarea#bot-memory')
    expect(textarea.element.value).toBe('默认使用中文总结')
    const deleteBtn = wrapper.get('button.preference-delete')
    expect(deleteBtn.attributes('disabled')).toBeUndefined()

    await textarea.setValue('使用要点列表输出')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toBe('已保存记忆')
    expect(serverMemory).toBe('使用要点列表输出')

    await deleteBtn.trigger('click')
    const dialog = document.body.querySelector('dialog.confirm-dialog')
    expect(dialog).not.toBeNull()
    expect(dialog?.textContent).toContain('删除 Bot 记忆')

    dialog?.querySelector<HTMLButtonElement>('button.danger-button')?.click()
    await flushPromises()
    expect(dialog?.querySelector('.error')?.textContent).toContain('删除记忆失败')

    dialog?.querySelector<HTMLButtonElement>('button.danger-button')?.click()
    await flushPromises()

    expect(document.body.querySelector('dialog.confirm-dialog')).toBeNull()
    expect(textarea.element.value).toBe('')
    expect(serverMemory).toBe('')
    expect(wrapper.get('[role="status"]').text()).toBe('已删除记忆')
    expect(wrapper.get('button.preference-delete').attributes('disabled')).toBeDefined()
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/bots/b1/memory',
      expect.objectContaining({
        method: 'DELETE',
        headers: expect.objectContaining({ 'X-CSRF-Token': 'csrf-mem' }),
      }),
    )

    wrapper.unmount()
  })
})
