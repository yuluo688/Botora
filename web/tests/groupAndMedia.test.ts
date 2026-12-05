import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { setCsrfProvider } from '@/api/client'
import BotModelControl from '@/components/chat/BotModelControl.vue'
import BotTurnBody from '@/components/chat/BotTurnBody.vue'
import ChatModelPicker from '@/components/chat/ChatModelPicker.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import GroupChatPanel from '@/components/chat/GroupChatPanel.vue'
import ImageLightbox from '@/components/common/ImageLightbox.vue'
import MarkdownText from '@/components/common/MarkdownText.vue'
import GroupFormDialog from '@/components/group/GroupFormDialog.vue'
import GroupInspector from '@/components/group/GroupInspector.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import { copyMessageToClipboard } from '@/composables/useChatThread'
import { copyTextToClipboard } from '@/utils/clipboard'
import { parseMarkdown } from '@/utils/markdown'
import type { Bot, ChatGroup, GroupConversation, SessionInfo } from '@/types'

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
  name: '架构与产品评审组',
  topic: '对齐需求边界并检查多 Bot 协作流程',
  mode: 'discuss',
  max_rounds: 3,
  pinned: true,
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

describe('Markdown code blocks and ImageLightbox', () => {
  it('parses fenced code language tags and renders copy header', () => {
    const blocks = parseMarkdown('```ts\nconst ok = true\n```')
    expect(blocks).toEqual([{ type: 'code', code: 'const ok = true', lang: 'ts' }])

    const wrapper = mount(MarkdownText, {
      props: { text: '```ts\nconst ok = true\n```' },
    })
    expect(wrapper.find('.code-lang').text()).toBe('ts')
    expect(wrapper.find('.code-copy-btn').text()).toContain('复制')
  })

  it('navigates, zooms, and closes ImageLightbox', async () => {
    const wrapper = mount(ImageLightbox, {
      props: {
        images: [
          { src: '/api/chat-images/i1', name: 'first.png', caption: '100 × 100' },
          { src: '/api/chat-images/i2', name: 'second.png', caption: '200 × 200' },
        ],
      },
      global: { stubs: { Teleport: true } },
    })

    expect(wrapper.text()).toContain('first.png')
    expect(wrapper.text()).toContain('1 / 2')

    await wrapper.find('button[aria-label="下一张"]').trigger('click')
    expect(wrapper.text()).toContain('second.png')
    expect(wrapper.text()).toContain('2 / 2')

    const zoomBtn = wrapper
      .findAll('button.lightbox-btn')
      .find((btn) => btn.text().includes('放大查看'))
    expect(zoomBtn).toBeTruthy()
    await zoomBtn!.trigger('click')
    expect(wrapper.find('.lightbox-stage').classes()).toContain('zoomed')

    await wrapper.find('button[aria-label="关闭预览"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
})

describe('ChatPanel and BotTurnBody', () => {
  it('renders uploaded image grid, stacked notices, and cross-bot exchanges without process clutter', async () => {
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
              prompt: '帮我让架构师复核这张截图',
              reply: '已经完成复核，结论清晰。',
              state: 'succeeded',
              message: '已完成回复',
              notices: ['我先请技术架构师看下截图重点。'],
              created_at: '2026-11-24T11:00:00Z',
              input_images: [
                {
                  id: 'img1',
                  name: 'wireframe.png',
                  mime_type: 'image/png',
                  width: 640,
                  height: 480,
                  size: 20480,
                },
              ],
              steps: [
                {
                  id: 1,
                  task_id: 't1',
                  type: 'step',
                  message: '读取截图要点',
                  time: '2026-11-24T11:00:02Z',
                },
              ],
              exchanges: [
                {
                  id: 'ex1',
                  seq: 1,
                  from_bot_id: 'b1',
                  to_bot_id: 'b2',
                  to_bot_name: '技术架构',
                  prompt: '这个接口并发安全吗？',
                  reply: '按 Bot 串行队列保护，状态安全。',
                  state: 'succeeded',
                  created_at: '2026-11-24T11:00:05Z',
                },
              ],
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    expect(wrapper.find('.user-image-tile img').attributes('src')).toBe('/api/chat-images/img1')
    expect(wrapper.find('.user-message-stack .user-image-grid').exists()).toBe(true)
    expect(wrapper.find('.chat-bubble.prompt .user-image-grid').exists()).toBe(false)
    expect(wrapper.find('.assistant-progress-list').text()).toContain('我先请技术架构师看下截图重点。')
    expect(wrapper.find('.bot-exchanges').text()).toContain('技术架构')
    expect(wrapper.find('.bot-exchanges').text()).toContain('按 Bot 串行队列保护，状态安全。')
    expect(wrapper.text()).not.toContain('执行过程')
    expect(wrapper.text()).not.toContain('已领取')
    expect(wrapper.find('.assistant-message > header').exists()).toBe(false)
    expect(wrapper.find('.assistant-message > strong').exists()).toBe(false)
    expect(wrapper.find('.assistant-message > .bot-avatar').exists()).toBe(false)
    expect(wrapper.findAll('.message-hover-actions').length).toBeGreaterThanOrEqual(2)
  })

  it('renders markdown formatting inside cross-bot exchange replies', () => {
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
              prompt: '请协作给出行前清单',
              reply: '已汇总最终方案。',
              state: 'succeeded',
              message: '已完成回复',
              created_at: '2026-12-04T15:30:00Z',
              exchanges: [
                {
                  id: 'ex-md',
                  seq: 1,
                  from_bot_id: 'b1',
                  to_bot_id: 'b2',
                  to_bot_name: '项目执行助手',
                  prompt: '列一份轻量行前清单',
                  reply: '## 轻量行前清单\n\n### 出发前确认\n- **目的地与交通**：核实 `12306` 班次\n- 查看 [清单文件](sandbox:/workspace/checklist.md)',
                  state: 'succeeded',
                  created_at: '2026-12-04T15:30:02Z',
                },
              ],
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    const exchangeReply = wrapper.find('.bot-exchange-reply .markdown-text')
    expect(exchangeReply.exists()).toBe(true)
    expect(exchangeReply.find('h3').text()).toBe('轻量行前清单')
    expect(exchangeReply.find('h4').text()).toBe('出发前确认')
    expect(exchangeReply.find('ul li strong').text()).toBe('目的地与交通')
    expect(exchangeReply.find('ul li code').text()).toBe('12306')
    expect(exchangeReply.find('a').attributes('href')).toBe('/api/bots/b2/files/download?path=checklist.md')
  })

  it('shows lightweight process link inside bot-live-status while active and restores chat-process card after completion', async () => {
    const progressText = '已在后台启动命令 · bg-b86aeaec5d5b (PID 1531664)'
    const runningTurn = {
      id: 2,
      task_id: 't2',
      kind: 'chat',
      prompt: '启动预览服务',
      state: 'running' as const,
      message: '正在执行',
      progress: progressText,
      created_at: '2026-12-02T12:00:00Z',
      steps: [
        { id: 1, task_id: 't2', type: 'step', message: '安装依赖', time: '2026-12-02T12:00:01Z' },
        { id: 2, task_id: 't2', type: 'step', message: progressText, time: '2026-12-02T12:00:02Z' },
      ],
    }
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBots[0]!,
        bots: sampleBots,
        draft: '',
        session: activeSession,
        taskState: (entry) => (entry?.state === 'running' ? '运行中' : '已回复'),
        conversation: { id: 'b1', turns: [runningTurn] },
      },
      global: { stubs: { Teleport: true } },
    })

    expect(wrapper.get('.bot-live-text').text()).toBe(progressText)
    expect(wrapper.find('.chat-process').exists()).toBe(false)
    const inlineProcessBtn = wrapper.get('.bot-live-process-btn')
    expect(inlineProcessBtn.text()).toContain('查看过程')
    await inlineProcessBtn.trigger('click')
    expect(wrapper.emitted('task')?.[0]).toEqual([{ id: 't2', bot_id: 'b1' }])

    await wrapper.setProps({
      conversation: {
        id: 'b1',
        turns: [{ ...runningTurn, state: 'succeeded', reply: '预览服务已就绪。' }],
      },
    })
    expect(wrapper.find('.bot-live-status').exists()).toBe(false)
    expect(wrapper.get('.chat-process-status').text()).toBe('已回复 · 2 步')
  })

  it('keeps composer toolbar uncluttered and lets ChatModelPicker switch reasoning effort alongside model', async () => {
    const panel = mount(ChatPanel, {
      props: {
        bot: sampleBots[0]!,
        bots: sampleBots,
        draft: '',
        session: activeSession,
        taskState: () => '空闲',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })
    expect(panel.find('.composer-toolbar [aria-label="思考程度"]').exists()).toBe(false)

    const picker = mount(ChatModelPicker, {
      props: {
        options: [
          { value: '', label: '使用全局默认模型' },
          { value: 'p1\0gpt-5.4', label: 'gpt-5.4' },
        ],
        value: '',
        effort: '',
      },
      global: { stubs: { Teleport: true } },
    })

    const chips = picker.findAll('.chat-effort-chip')
    expect(chips.length).toBeGreaterThanOrEqual(7)
    expect(chips[0]?.attributes('aria-pressed')).toBe('true')

    const highChip = chips.find((el) => el.text().includes('高 (high)'))
    expect(highChip).toBeDefined()
    await highChip!.trigger('click')
    expect(picker.emitted('change-effort')?.[0]).toEqual(['high'])

    await picker.setProps({ effort: 'high' })
    expect(picker.findAll('.chat-effort-chip').find((el) => el.text().includes('高 (high)'))?.attributes('aria-pressed')).toBe('true')
  })

  it('merges model and reasoning effort into a single BotModelControl pill and popover', async () => {
    const control = mount(BotModelControl, {
      props: {
        id: 'header-model-control',
        options: [
          { value: '', label: '使用全局默认模型', triggerLabel: 'gpt-5.4' },
          { value: 'p1\0claude-opus-4', label: 'claude-opus-4', group: 'Anthropic' },
        ],
        modelValue: '',
        effort: '',
      },
    })

    const trigger = control.find('#header-model-control')
    expect(trigger.text()).toContain('gpt-5.4')
    expect(trigger.text()).toContain('思考: 默认')
    expect(control.find('.bot-model-menu').exists()).toBe(false)

    await trigger.trigger('click')
    expect(control.find('.bot-model-menu').exists()).toBe(true)

    const highChip = control.findAll('.bot-effort-chip').find((el) => el.text().includes('高 (high)'))
    expect(highChip).toBeDefined()
    await highChip!.trigger('click')
    expect(control.emitted('change-effort')?.[0]).toEqual(['high'])
    expect(control.find('.bot-model-menu').exists()).toBe(true)

    await control.setProps({ effort: 'high' })
    expect(trigger.text()).toContain('思考: 高')
    expect(trigger.attributes('data-effort')).toBe('high')

    const modelOption = control.findAll('.bot-model-menu-list [role="option"]').find((el) => el.text().includes('claude-opus-4'))
    expect(modelOption).toBeDefined()
    await modelOption!.trigger('click')
    expect(control.emitted('change-model')?.[0]).toEqual(['p1\0claude-opus-4'])
    expect(control.find('.bot-model-menu').exists()).toBe(false)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('emits BotTurnBody takeover actions cleanly without redundant stop buttons', async () => {
    const running = mount(BotTurnBody, {
      props: {
        state: 'running',
        progress: '正在与技术架构核对方案',
        canTakeover: true,
        controlsActive: true,
      },
    })

    expect(running.find('.bot-live-status').text()).toContain('正在与技术架构核对方案')
    expect(running.find('button.stop-task-btn').exists()).toBe(false)
    await running.find('.bot-live-actions button').trigger('click')
    expect(running.emitted('takeover')).toHaveLength(1)

    const waiting = mount(BotTurnBody, {
      props: {
        state: 'waiting_user',
        fallbackNotice: '需要你接管完成验证',
        canTakeover: true,
        controlsActive: true,
      },
    })

    expect(waiting.find('.takeover-card .chat-bubble.reply').text()).toBe('需要你接管完成验证')
    await waiting.find('.takeover-card button').trigger('click')
    expect(waiting.emitted('takeover')).toHaveLength(1)
  })

  it('turns send-button into stop when busy and empty, and switches back to send for interjection when draft has text', async () => {
    setCsrfProvider(() => 'csrf-stop')
    const fetchCalls: string[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        fetchCalls.push(String(input))
        return new Response(JSON.stringify({ id: 't-run', state: 'cancelled', version: 3 }), { status: 200 })
      }),
    )

    const busyBot: Bot = {
      ...sampleBots[0]!,
      task: {
        id: 't-run',
        bot_id: 'b1',
        goal: '分析报告',
        kind: 'chat',
        state: 'running',
        version: 2,
        run_id: 'r1',
        message: '正在思考',
        created_at: '2026-11-24T11:00:00Z',
        updated_at: '2026-11-24T11:00:05Z',
      },
    }

    const chatEmpty = mount(ChatPanel, {
      props: {
        bot: busyBot,
        bots: sampleBots,
        draft: '',
        session: activeSession,
        controlsActive: true,
        taskState: () => '运行中',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })

    const stopBtn = chatEmpty.find('button.send-button.is-stop')
    expect(stopBtn.exists()).toBe(true)
    expect(stopBtn.attributes('aria-label')).toBe('停止任务')
    expect(chatEmpty.find('.working-banner').exists()).toBe(false)
    await stopBtn.trigger('click')
    await flushPromises()
    expect(fetchCalls.some((url) => url.includes('/api/tasks/t-run/cancel'))).toBe(true)
    chatEmpty.unmount()

    const chatInterject = mount(ChatPanel, {
      props: {
        bot: busyBot,
        bots: sampleBots,
        draft: '顺便看下附件',
        session: activeSession,
        controlsActive: true,
        taskState: () => '运行中',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })

    expect(chatInterject.find('button.send-button.is-stop').exists()).toBe(false)
    const sendBtn = chatInterject.find('button.send-button')
    expect(sendBtn.attributes('aria-label')).toBe('排队发送')
    await chatInterject.find('form.chat-compose').trigger('submit')
    expect(chatInterject.emitted('send')).toEqual([[{ imageIds: [], fileIds: [], newTask: true }]])
    chatInterject.unmount()

    fetchCalls.length = 0
    const runningGroup: ChatGroup = {
      ...sampleGroup,
      active_run: {
        id: 'gr-1',
        group_id: 'g1',
        trigger_message_id: 1,
        state: 'running',
        current_round: 1,
        max_rounds: 3,
        bot_reply_count: 0,
        created_at: '2026-11-24T11:00:00Z',
        updated_at: '2026-11-24T11:00:02Z',
      },
    }
    const runningGroupConv: GroupConversation = {
      id: 'g1',
      group: runningGroup,
      messages: [],
    }

    const groupEmpty = mount(GroupChatPanel, {
      props: {
        group: runningGroup,
        bots: sampleBots,
        draft: '',
        conversation: runningGroupConv,
        session: activeSession,
        controlsActive: true,
        taskState: () => '运行中',
      },
      global: { stubs: { Teleport: true } },
    })

    const grpStopBtn = groupEmpty.find('button.send-button.is-stop')
    expect(grpStopBtn.exists()).toBe(true)
    await grpStopBtn.trigger('click')
    await flushPromises()
    expect(fetchCalls.some((url) => url.includes('/api/groups/g1/stop'))).toBe(true)
    groupEmpty.unmount()

    const groupInterject = mount(GroupChatPanel, {
      props: {
        group: runningGroup,
        bots: sampleBots,
        draft: '@技术架构 补充一句',
        conversation: runningGroupConv,
        session: activeSession,
        controlsActive: true,
        taskState: () => '运行中',
      },
      global: { stubs: { Teleport: true } },
    })

    expect(groupInterject.find('button.send-button.is-stop').exists()).toBe(false)
    expect(groupInterject.find('button.send-button').attributes('aria-label')).toBe('排队发送')
    await groupInterject.find('form.chat-compose').trigger('submit')
    expect(groupInterject.emitted('send')).toHaveLength(1)
    expect(groupInterject.emitted('send')?.[0]?.[0]).toMatchObject({ newTask: true })
    groupInterject.unmount()
  })
})

describe('Group chat components and BotSidebar integration', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('omits quick-bar/mention-button clutter and supports @mention autocomplete & sending in GroupChatPanel', async () => {
    const conv: GroupConversation = {
      id: 'g1',
      group: sampleGroup,
      messages: [
        {
          id: 10,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b2',
          round: 1,
          body: '建议先完成回归检查。',
          state: 'succeeded',
          created_at: '2026-11-24T11:05:00Z',
        },
      ],
    }

    const wrapper = mount(GroupChatPanel, {
      props: {
        group: sampleGroup,
        bots: sampleBots,
        draft: '',
        conversation: conv,
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })

    expect(wrapper.find('.group-round-tag').exists()).toBe(false)
    expect(wrapper.find('.group-quick-wrap').exists()).toBe(false)
    expect(wrapper.find('.group-run-summary').exists()).toBe(false)
    expect(wrapper.find('.group-quick-bar').exists()).toBe(false)
    expect(wrapper.find('.group-pill-btn').exists()).toBe(false)
    const mentionButton = wrapper.get('button[aria-label="选择群成员"]')
    await mentionButton.trigger('click')
    expect(mentionButton.attributes('aria-expanded')).toBe('true')
    expect(wrapper.emitted('update:draft')?.[0]?.[0]).toBe('@')
    await mentionButton.trigger('click')
    expect(wrapper.text()).not.toContain('第 1 轮')
    expect(wrapper.text()).not.toContain('最多 3 轮')
    expect(wrapper.find('textarea#group-chat-message').attributes('maxlength')).toBeUndefined()

    const textarea = wrapper.find('textarea#group-chat-message')
    ;(textarea.element as HTMLTextAreaElement).value = '@'
    ;(textarea.element as HTMLTextAreaElement).setSelectionRange(1, 1)
    await wrapper.setProps({ draft: '@' })
    await textarea.trigger('input')
    const option = wrapper
      .findAll('.mention-popover button')
      .find((btn) => btn.text().includes('技术架构'))
    expect(option).toBeTruthy()
    await option!.trigger('click')

    const drafts = wrapper.emitted('update:draft')
    expect(drafts?.some((entry) => entry[0].includes('@技术架构'))).toBe(true)

    await wrapper.setProps({ draft: `@技术架构 ${'长'.repeat(2500)}` })
    expect(wrapper.find('.char-count').exists()).toBe(false)
    await wrapper.find('form.chat-compose').trigger('submit')
    const sent = wrapper.emitted('send')
    expect(sent?.[0]?.[0]).toEqual({ mentions: ['b2'], imageIds: [], fileIds: [] })

    await wrapper.setProps({ draft: '请@技术架构帮我看下，不要误识别 name@产品策划' })
    await wrapper.find('form.chat-compose').trigger('submit')
    expect(wrapper.emitted('send')?.[1]?.[0]).toEqual({ mentions: ['b2'], imageIds: [], fileIds: [] })
  })

  it('renders group list and emits select-group / create-group from BotSidebar', async () => {
    const noopMenu = vi.fn()
    const wrapper = mount(BotSidebar, {
      props: {
        bots: sampleBots,
        filteredBots: sampleBots,
        activeBot: 'b1',
        groups: [sampleGroup],
        filteredGroups: [sampleGroup],
        activeGroup: 'g1',
        activeMode: 'group',
        search: '',
        globalPage: 'chat',
        canManageSettings: true,
        view: 'dashboard',
        locking: false,
        status: '已连接',
        syncError: '',
        updated: '12:00',
        getMenuItems: () => [],
        onMenuOpen: noopMenu,
        onMenuKeyboard: noopMenu,
        onMenuPressStart: noopMenu,
        onMenuMove: noopMenu,
        onMenuCancel: noopMenu,
        onMenuClick: () => true,
      },
    })

    expect(wrapper.find('.capacity-block').exists()).toBe(false)
    expect(wrapper.find('.group-row').attributes('aria-current')).toBe('true')
    expect(wrapper.find('.group-row-avatar').exists()).toBe(true)
    expect(wrapper.get('.group-row .bot-snippet').text()).toBe('2 位成员')

    await wrapper.find('.group-row').trigger('click')
    expect(wrapper.emitted('select-group')?.[0]).toEqual(['g1'])

    await wrapper.find('button[aria-label="新建群聊"]').trigger('click')
    expect(wrapper.emitted('create-group')).toHaveLength(1)
  })

  it('toggles group members cleanly in GroupFormDialog and emits actions from GroupInspector', async () => {
    const dialogWrapper = mount(GroupFormDialog, {
      props: {
        bots: sampleBots,
        editing: false,
        saving: false,
        error: '',
        name: '联合评审',
        topic: '验证前后端联调',
        mode: 'discuss',
        memberIds: ['b1', 'b2'],
      },
    })
    expect(dialogWrapper.findAll('.group-member-option.selected')).toHaveLength(2)
    expect(dialogWrapper.find('#group-rounds').exists()).toBe(false)

    const inspector = mount(GroupInspector, {
      props: {
        group: sampleGroup,
        bots: sampleBots,
        selectedMemberId: 'b1',
      },
    })
    await inspector.find('button').trigger('click')
    expect(inspector.emitted('edit-group')).toHaveLength(1)
  })

  it('renders group run convergence summary and supports lightbox image reuse & group forward', async () => {
    const convergedGroup: ChatGroup = {
      ...sampleGroup,
      last_run: {
        id: 'run1',
        group_id: 'g1',
        trigger_message_id: 9,
        state: 'completed',
        current_round: 2,
        max_rounds: 3,
        bot_reply_count: 3,
        created_at: '2026-11-24T12:00:00Z',
        updated_at: '2026-11-24T12:01:00Z',
      },
    }
    const conv: GroupConversation = {
      id: 'g1',
      group: convergedGroup,
      messages: [
        {
          id: 9,
          group_id: 'g1',
          sender_type: 'user',
          body: '讨论一下',
          state: 'succeeded',
          created_at: '2026-11-24T12:00:00Z',
        },
        {
          id: 10,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b1',
          group_run_id: 'run1',
          round: 2,
          body: '结论已明确，讨论结束。',
          state: 'succeeded',
          created_at: '2026-11-24T12:01:00Z',
        },
      ],
    }

    const gPanel = mount(GroupChatPanel, {
      props: {
        group: convergedGroup,
        bots: sampleBots,
        draft: '',
        conversation: conv,
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })
    expect(gPanel.find('.group-run-summary').exists()).toBe(false)
    expect(gPanel.find('.group-quick-wrap').exists()).toBe(false)
    expect(gPanel.find('.assistant-message > header .bot-avatar').exists()).toBe(true)
    expect(gPanel.find('.assistant-message > header strong').text()).toBe('产品策划')

    const imgInfo = {
      id: 'img-forward-1',
      name: 'ui.png',
      mime_type: 'image/png',
      width: 320,
      height: 180,
      size: 4096,
    }
    const lb = mount(ImageLightbox, {
      props: {
        canReuse: true,
        groups: [sampleGroup],
        images: [{ src: '/api/chat-images/img-forward-1', name: 'ui.png', chatImage: imgInfo }],
      },
      global: { stubs: { Teleport: true } },
    })

    const reuseBtn = lb.findAll('button.lightbox-btn').find((b) => b.text().includes('引用到输入栏'))
    expect(reuseBtn).toBeTruthy()
    await reuseBtn!.trigger('click')
    expect(lb.emitted('reuse')?.[0]).toEqual([imgInfo])

    await lb.get('[aria-label="转发图片到群聊"]').trigger('click')
    expect(lb.emitted('forward-group')).toBeUndefined()
    const destination = lb.get('[role="listbox"] [role="option"]')
    expect(destination.text()).toContain('架构与产品评审组')
    await destination.trigger('click')
    expect(lb.emitted('forward-group')?.[0]).toEqual([imgInfo, 'g1'])
  })

  it('collapses repeated timestamps within 30 minutes in GroupChatPanel', () => {
    const conv: GroupConversation = {
      id: 'g1',
      group: sampleGroup,
      messages: [
        {
          id: 1,
          group_id: 'g1',
          sender_type: 'user',
          body: '第一条消息',
          state: 'succeeded',
          created_at: '2026-11-24T12:00:00Z',
        },
        {
          id: 2,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b1',
          round: 1,
          body: '十八分钟后回复',
          state: 'succeeded',
          created_at: '2026-11-24T12:18:10Z',
        },
        {
          id: 3,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b2',
          round: 1,
          body: '三十五分钟后补充',
          state: 'succeeded',
          created_at: '2026-11-24T12:55:00Z',
        },
      ],
    }

    const wrapper = mount(GroupChatPanel, {
      props: {
        group: sampleGroup,
        bots: sampleBots,
        draft: '',
        conversation: conv,
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })

    expect(wrapper.findAll('.message-time')).toHaveLength(2)
    expect(wrapper.findAll('.assistant-message header .group-message-clock')).toHaveLength(2)
  })

  it('marks consecutive messages from the same sender only when not separated by a time divider', () => {
    const conv: GroupConversation = {
      id: 'g1',
      group: sampleGroup,
      messages: [
        {
          id: 1,
          group_id: 'g1',
          sender_type: 'user',
          body: '第一条用户消息',
          state: 'succeeded',
          created_at: '2026-11-24T12:00:00Z',
        },
        {
          id: 2,
          group_id: 'g1',
          sender_type: 'user',
          body: '第二条用户补充',
          state: 'succeeded',
          created_at: '2026-11-24T12:01:00Z',
        },
        {
          id: 3,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b1',
          round: 1,
          body: 'b1 第一条回复',
          state: 'succeeded',
          created_at: '2026-11-24T12:02:00Z',
        },
        {
          id: 4,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b1',
          round: 2,
          body: 'b1 连续第二条回复',
          state: 'succeeded',
          created_at: '2026-11-24T12:03:00Z',
        },
        {
          id: 5,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b2',
          round: 2,
          body: 'b2 接着回复',
          state: 'succeeded',
          created_at: '2026-11-24T12:04:00Z',
        },
        {
          id: 6,
          group_id: 'g1',
          sender_type: 'bot',
          sender_bot_id: 'b2',
          round: 3,
          body: '40 分钟后 b2 再次回复',
          state: 'succeeded',
          created_at: '2026-11-24T12:44:00Z',
        },
      ],
    }

    const wrapper = mount(GroupChatPanel, {
      props: {
        group: sampleGroup,
        bots: sampleBots,
        draft: '',
        conversation: conv,
        session: activeSession,
        taskState: () => '已完成',
      },
      global: { stubs: { Teleport: true } },
    })

    const turns = wrapper.findAll('.chat-turn')
    expect(turns).toHaveLength(6)
    expect(turns.map((item) => item.classes().includes('same-sender'))).toEqual([
      false,
      true,
      false,
      true,
      false,
      false,
    ])
  })

  it('supports any-file attachment upload and standalone user file chips', async () => {
    setCsrfProvider(() => 'csrf-files')
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.startsWith('/api/chat-files?')) {
        return new Response(
          JSON.stringify({
            id: 'file-pdf-1',
            name: 'design-spec.pdf',
            mime_type: 'application/pdf',
            size: 2048,
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    vi.stubGlobal('fetch', fetchMock)

    const chatWithFiles = mount(ChatPanel, {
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
              id: 101,
              task_id: 't-file-1',
              kind: 'chat',
              prompt: '请帮我总结附件重点',
              state: 'succeeded',
              message: '已完成',
              reply: '已阅览附件内容。',
              created_at: '2026-11-24T12:00:00Z',
              input_files: [
                {
                  id: 'f-existing',
                  name: 'meeting-notes.md',
                  mime_type: 'text/markdown',
                  size: 1536,
                },
              ],
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    const attachBtn = chatWithFiles.find('.composer-tool-btn')
    expect(attachBtn.attributes('aria-label')).toBe('上传附件')
    const fileInput = chatWithFiles.find('form.chat-compose input[type="file"]')
    expect(fileInput.attributes('accept')).toBeUndefined()

    // Attached files render outside .chat-bubble.prompt inside .user-message-stack
    expect(chatWithFiles.findAll('.user-message-stack .user-file-chip')).toHaveLength(1)
    expect(chatWithFiles.find('.user-file-chip').attributes('href')).toBe('/api/chat-files/f-existing')
    expect(chatWithFiles.find('.chat-bubble.prompt').text()).not.toContain('meeting-notes.md')

    // Trigger uploading a PDF via drop onto the chat pane
    const pdfFile = new File(['%PDF-1.4\nhello'], 'design-spec.pdf', { type: 'application/pdf' })
    await chatWithFiles.find('section').trigger('drop', {
      dataTransfer: { files: [pdfFile], types: ['Files'] },
    })
    await flushPromises()

    expect(fetchMock).toHaveBeenCalled()
    expect(String(fetchMock.mock.calls[0]?.[0])).toContain('/api/chat-files?name=design-spec.pdf')
    expect(chatWithFiles.find('.composer-file-chip .composer-file-name').text()).toBe('design-spec.pdf')

    await chatWithFiles.setProps({ submission: { accepted: 'edited-reply', preserveDraft: true } })
    expect(chatWithFiles.find('.composer-file-chip .composer-file-name').text()).toBe('design-spec.pdf')

    // Attachment-only send works
    await chatWithFiles.find('form.chat-compose').trigger('submit')
    expect(chatWithFiles.emitted('send')?.[0]?.[0]).toEqual({
      imageIds: [],
      fileIds: ['file-pdf-1'],
    })
    chatWithFiles.unmount()

    const groupWithFiles = mount(GroupChatPanel, {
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
              id: 21,
              group_id: 'g1',
              sender_type: 'user',
              body: '',
              state: 'succeeded',
              created_at: '2026-11-24T12:05:00Z',
              input_files: [
                {
                  id: 'f-grp-1',
                  name: 'roadmap.csv',
                  mime_type: 'text/csv',
                  size: 512,
                },
              ],
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    expect(groupWithFiles.find('.composer-tool-btn').attributes('aria-label')).toBe('上传附件')
    expect(groupWithFiles.find('form.chat-compose input[type="file"]').attributes('accept')).toBeUndefined()
    expect(groupWithFiles.findAll('.user-message-stack .user-file-chip')).toHaveLength(1)
    expect(groupWithFiles.find('.user-file-chip').text()).toContain('roadmap.csv')
    expect(groupWithFiles.find('.chat-bubble.prompt').exists()).toBe(false)
    groupWithFiles.unmount()
  })

  it('preserves native touch text selection and opens WeChat-style message popover without bottom sheet hijacking', async () => {
    vi.useFakeTimers()
    try {
      vi.stubGlobal(
        'matchMedia',
        vi.fn((query: string) => ({
          matches:
            query.includes('max-width: 850px') ||
            query.includes('hover: none') ||
            query.includes('pointer: coarse'),
          media: query,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
        })),
      )

      const chat = mount(ChatPanel, {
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
                prompt: '请总结今天的工作进展',
                reply: '已完成接口重构与前端构建验证。',
                state: 'succeeded',
                message: '已完成',
                created_at: '2026-11-24T12:00:00Z',
              },
            ],
          },
        },
        global: { stubs: { Teleport: true } },
      })

      const userStack = chat.get('.user-message-stack')
      await userStack.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 120 })
      vi.advanceTimersByTime(650)
      await flushPromises()
      expect(chat.find('.context-menu').exists()).toBe(false)
      // Releasing a long-press does not open the tap popover
      await userStack.trigger('click', { clientX: 100, clientY: 120 })
      expect(chat.find('.message-action-popover').exists()).toBe(false)
      expect(userStack.classes()).not.toContain('menu-active')

      const touchCtx = new MouseEvent('contextmenu', { bubbles: true, cancelable: true })
      Object.defineProperty(touchCtx, 'pointerType', { value: 'touch' })
      userStack.element.dispatchEvent(touchCtx)
      await flushPromises()
      expect(touchCtx.defaultPrevented).toBe(false)
      expect(chat.find('.context-menu').exists()).toBe(false)

      // Tapping user message opens floating popover (while active text selection suppresses toggling)
      const getSelectionSpy = vi.spyOn(window, 'getSelection').mockReturnValue({
        isCollapsed: false,
        toString: () => '工作进展',
        rangeCount: 0,
        removeAllRanges: vi.fn(),
        addRange: vi.fn(),
      } as unknown as Selection)
      await userStack.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 120 })
      await userStack.trigger('click', { clientX: 100, clientY: 120 })
      expect(chat.find('.message-action-popover').exists()).toBe(false)
      getSelectionSpy.mockRestore()

      await userStack.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 120 })
      await userStack.trigger('click', { clientX: 100, clientY: 120 })
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(true)
      expect(chat.find('.action-sheet').exists()).toBe(false)
      expect(userStack.classes()).toContain('menu-active')
      expect(chat.find('.message-action-popover').text()).toContain('编辑并重发')

      await chat.get('.assistant-message').trigger('click')
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(false)
      expect(userStack.classes()).not.toContain('menu-active')

      await userStack.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 120 })
      await userStack.trigger('click', { clientX: 100, clientY: 120 })
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(true)
      await userStack.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 120 })
      await userStack.trigger('click', { clientX: 100, clientY: 120 })
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(false)

      // More actions button on assistant reply opens compact WeChat-style popover (never bottom sheet)
      const moreBtn = chat.get('.assistant-actions .mobile-action-more')
      await moreBtn.trigger('click')
      await flushPromises()
      expect(chat.find('.context-menu').exists()).toBe(true)
      expect(chat.find('.message-action-popover').exists()).toBe(true)
      expect(chat.find('.action-sheet').exists()).toBe(false)
      expect(chat.find('.message-action-popover').text()).toContain('复制 Markdown')
      expect(chat.find('.message-action-popover').text()).toContain('保存为 Skill')
      expect(moreBtn.attributes('aria-expanded')).toBe('true')

      // Selecting an action executes it and closes the popover
      const quoteBtn = chat
        .findAll('.message-action-popover [role="menuitem"]')
        .find((btn) => btn.text().includes('引用回复'))
      expect(quoteBtn).toBeTruthy()
      await quoteBtn!.trigger('click')
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(false)
      expect(chat.find('.quote-strip').text()).toContain('已完成接口重构与前端构建验证。')

      // Tapping the same toggle button again closes the open popover cleanly
      await moreBtn.trigger('click')
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(true)
      await moreBtn.trigger('click')
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(false)

      // Switching directly from assistant popover to user bubble popover via pointerdown + click works cleanly
      await moreBtn.trigger('click')
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(true)
      await userStack.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 120 })
      await userStack.trigger('click', { clientX: 100, clientY: 120 })
      await flushPromises()
      expect(chat.find('.message-action-popover').exists()).toBe(true)
      expect(userStack.classes()).toContain('menu-active')
      expect(chat.find('.message-action-popover').text()).toContain('编辑并重发')
      chat.unmount()

      const groupChat = mount(GroupChatPanel, {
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
                id: 1,
                group_id: 'g1',
                sender_type: 'user',
                body: '群内同步一下结论',
                state: 'succeeded',
                created_at: '2026-11-24T12:00:00Z',
              },
              {
                id: 2,
                group_id: 'g1',
                sender_type: 'bot',
                sender_bot_id: 'b1',
                round: 1,
                body: '收到，已经整理好要点。',
                state: 'succeeded',
                created_at: '2026-11-24T12:01:00Z',
              },
            ],
          },
        },
        global: { stubs: { Teleport: true } },
      })

      await groupChat.get('.group-actions-toggle').trigger('click')
      await flushPromises()
      expect(groupChat.find('.message-action-popover').exists()).toBe(true)
      expect(groupChat.find('.action-sheet').exists()).toBe(false)
      expect(groupChat.find('.message-action-popover').text()).toContain('@ 产品策划')
      await groupChat.get('.chat-log').trigger('click')
      await flushPromises()
      expect(groupChat.find('.message-action-popover').exists()).toBe(false)
      groupChat.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('positions MessageActionPopover above or below the anchor and handles keyboard navigation', async () => {
    const MessageActionPopover = (await import('@/components/common/MessageActionPopover.vue')).default
    const items = [
      { id: 'copy', label: '复制文本', icon: 'copy' as const },
      { id: 'quote', label: '引用回复', icon: 'quote' as const },
      { id: 'markdown', label: '复制 Markdown', icon: 'markdown' as const },
      { id: 'retry', label: '重新生成', icon: 'retry' as const },
      { id: 'skill-draft', label: '保存为 Skill', icon: 'file' as const },
      { separator: true as const },
      { id: 'delete', label: '删除消息', icon: 'delete' as const, danger: true },
    ]

    const above = mount(MessageActionPopover, {
      props: {
        menu: {
          x: 240,
          y: 360,
          items,
          title: '消息操作',
          data: {},
          anchor: { left: 210, top: 340, right: 270, bottom: 380, width: 60, height: 40 },
          popover: true,
        },
      },
      global: { stubs: { Teleport: true } },
    })
    await flushPromises()
    expect(above.get('.message-action-popover').classes()).toContain('placement-above')
    expect(above.get('.message-action-popover').classes()).toContain('cols-3')
    expect(above.findAll('[role="menuitem"]')).toHaveLength(6)
    expect(above.find('.menu-separator').exists()).toBe(false)
    above.unmount()

    const below = mount(MessageActionPopover, {
      props: {
        menu: {
          x: 40,
          y: 80,
          items: items.slice(0, 4),
          title: '消息操作',
          data: {},
          anchor: { left: 20, top: 72, right: 80, bottom: 104, width: 60, height: 32 },
          popover: true,
        },
      },
      global: { stubs: { Teleport: true } },
    })
    await flushPromises()
    expect(below.get('.message-action-popover').classes()).toContain('placement-below')
    expect(below.get('.message-action-popover').classes()).toContain('cols-4')
    await below.get('.message-action-popover').trigger('keydown', { key: 'Escape' })
    expect(below.emitted('close')).toHaveLength(1)
    below.unmount()
  })

  it('keeps desktop right-click contextmenu and falls back to execCommand copy when navigator.clipboard is unavailable', async () => {
    vi.stubGlobal(
      'matchMedia',
      vi.fn((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    )

    const chat = mount(ChatPanel, {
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
              id: 2,
              task_id: 't2',
              kind: 'chat',
              prompt: '桌面端右键测试',
              reply: '桌面端回复内容',
              state: 'succeeded',
              message: '已完成',
              created_at: '2026-11-24T12:00:00Z',
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    const mouseCtx = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })
    Object.defineProperty(mouseCtx, 'pointerType', { value: 'mouse' })
    chat.get('.user-message-stack').element.dispatchEvent(mouseCtx)
    await flushPromises()
    expect(mouseCtx.defaultPrevented).toBe(true)
    expect(chat.find('.context-menu').exists()).toBe(true)
    chat.unmount()

    const originalClipboard = navigator.clipboard
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
    const execMock = vi.fn(() => true)
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execMock })
    try {
      const ok = await copyTextToClipboard('局域网 HTTP 复制测试')
      expect(ok).toBe(true)
      expect(execMock).toHaveBeenCalledWith('copy')

      const toasts: string[] = []
      await copyMessageToClipboard('局域网 HTTP 复制测试', (msg) => toasts.push(msg))
      expect(toasts).toEqual(['已复制到剪贴板'])

      const dialog = document.createElement('dialog')
      dialog.open = true
      const button = document.createElement('button')
      dialog.appendChild(button)
      document.body.appendChild(dialog)
      try {
        button.focus()
        let textareaInsideDialog = false
        execMock.mockImplementationOnce(() => {
          textareaInsideDialog = dialog.querySelector('textarea') === document.activeElement
          return false
        })
        expect(await copyTextToClipboard('复制失败')).toBe(false)
        expect(textareaInsideDialog).toBe(true)
        expect(dialog.querySelector('textarea')).toBeNull()
        expect(document.activeElement).toBe(button)
      } finally {
        dialog.remove()
      }
    } finally {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: originalClipboard })
      Reflect.deleteProperty(document as unknown as Record<string, unknown>, 'execCommand')
    }
  })

  it('distinguishes normal input prompts from confirmation cards in composer hints', () => {
    const waitingPromptBot: Bot = {
      ...sampleBots[0]!,
      task: {
        id: 't-wait-input',
        bot_id: 'b1',
        goal: '登录华为云',
        state: 'waiting_user',
        version: 2,
        message: '提供华为云登录手机号',
        created_at: '2026-11-24T11:00:00Z',
        updated_at: '2026-11-24T11:00:05Z',
        kind: 'chat',
        pending_input: {
          prompt_id: 'p-phone',
          title: '提供华为云登录手机号',
          fields: [{ name: 'phone', label: '手机号', type: 'text', required: true }],
        },
      },
    }
    const promptChat = mount(ChatPanel, {
      props: {
        bot: waitingPromptBot,
        bots: sampleBots,
        draft: '改为手机号加密码',
        session: activeSession,
        taskState: () => '等待人工',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })
    expect(promptChat.get('textarea#chat-message').attributes('placeholder')).toBe(
      '任务进行中，Enter 排队发送，Ctrl+Enter 直接发送…',
    )
    expect(promptChat.get('button.send-button').attributes('aria-label')).toBe('排队发送')
    promptChat.unmount()

    const approvalBot: Bot = {
      ...sampleBots[0]!,
      task: {
        ...waitingPromptBot.task!,
        pending_input: {
          prompt_id: 'p-confirm',
          title: '确认执行操作',
          confirmation: true,
          options: [
            { id: 'approve', label: '允许这一次' },
            { id: 'deny', label: '拒绝执行' },
          ],
        },
      },
    }
    const approvalChat = mount(ChatPanel, {
      props: {
        bot: approvalBot,
        bots: sampleBots,
        draft: '继续',
        session: activeSession,
        taskState: () => '等待人工',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })
    expect(approvalChat.get('textarea#chat-message').attributes('placeholder')).toBe(
      '任务进行中，发送将排队等待（Ctrl+Enter 可直接发送）…',
    )
    expect(approvalChat.get('button.send-button').attributes('aria-label')).toBe('排队发送')
    approvalChat.unmount()
  })

  it('supports Enter queueing, desktop Ctrl+Enter direct-send, and mobile long-press floating direct-send button without extra toolbar plus button', async () => {
    const busyBot: Bot = {
      ...sampleBots[0]!,
      task: {
        id: 't-queue-ui',
        bot_id: 'b1',
        goal: '正在分析',
        kind: 'chat',
        state: 'running',
        version: 1,
        message: '正在思考',
        created_at: '2026-11-24T11:00:00Z',
        updated_at: '2026-11-24T11:00:02Z',
      },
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

    const desktopChat = mount(ChatPanel, {
      props: {
        bot: busyBot,
        bots: sampleBots,
        draft: '新任务草稿',
        session: activeSession,
        controlsActive: true,
        taskState: () => '运行中',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })

    expect(desktopChat.find('.composer-toolbar button[aria-label="发送为独立任务"]').exists()).toBe(false)
    expect(desktopChat.findAll('.composer-toolbar .composer-tool-btn')).toHaveLength(1)

    const textarea = desktopChat.get('textarea#chat-message')
    await textarea.trigger('keydown', { key: 'Enter' })
    await textarea.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await textarea.trigger('keydown', { key: 'Enter', metaKey: true })
    expect(desktopChat.emitted('send')).toEqual([
      [{ imageIds: [], fileIds: [], newTask: true }],
      [{ imageIds: [], fileIds: [], direct: true }],
      [{ imageIds: [], fileIds: [], direct: true }],
    ])
    desktopChat.unmount()

    const idleChat = mount(ChatPanel, {
      props: {
        bot: sampleBots[0]!,
        bots: sampleBots,
        draft: '空闲消息',
        session: activeSession,
        controlsActive: true,
        taskState: () => '空闲',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })
    await idleChat.get('textarea#chat-message').trigger('keydown', { key: 'Enter', ctrlKey: true })
    expect(idleChat.emitted('send')).toEqual([[{ imageIds: [], fileIds: [] }]])
    idleChat.unmount()

    vi.useFakeTimers()
    try {
      vi.stubGlobal(
        'matchMedia',
        vi.fn((query: string) => ({
          matches:
            query.includes('max-width: 850px') ||
            query.includes('hover: none') ||
            query.includes('pointer: coarse'),
          media: query,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
        })),
      )

      const mobileChat = mount(ChatPanel, {
        attachTo: document.body,
        props: {
          bot: busyBot,
          bots: sampleBots,
          draft: '手机端排队任务',
          session: activeSession,
          controlsActive: true,
          taskState: () => '运行中',
          conversation: { id: 'b1', turns: [] },
        },
        global: { stubs: { Teleport: true } },
      })

      const sendBtn = mobileChat.get('button.send-button')
      const form = mobileChat.get('form.chat-compose')

      // Moving too far during hold cancels long-press.
      await sendBtn.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 100, isPrimary: true })
      await sendBtn.trigger('pointermove', { pointerType: 'touch', clientX: 130, clientY: 100 })
      vi.advanceTimersByTime(500)
      await flushPromises()
      expect(mobileChat.find('.send-queue-popover').exists()).toBe(false)

      // Short tap queues when busy without opening direct-send popover.
      await sendBtn.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 100, isPrimary: true })
      vi.advanceTimersByTime(120)
      await sendBtn.trigger('pointerup', { pointerType: 'touch', clientX: 100, clientY: 100 })
      await form.trigger('submit')
      expect(mobileChat.find('.send-queue-popover').exists()).toBe(false)
      expect(mobileChat.emitted('send')).toEqual([[{ imageIds: [], fileIds: [], newTask: true }]])

      // Long press opens floating direct-send button and suppresses release click on send-button.
      await sendBtn.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 100, isPrimary: true })
      vi.advanceTimersByTime(460)
      await flushPromises()

      const popover = mobileChat.find('button.send-queue-popover')
      expect(popover.exists()).toBe(true)
      expect(popover.text()).toContain('直接发送')

      await sendBtn.trigger('pointerup', { pointerType: 'touch', clientX: 100, clientY: 100 })
      const releaseClick = new MouseEvent('click', { bubbles: true, cancelable: true })
      sendBtn.element.dispatchEvent(releaseClick)
      expect(releaseClick.defaultPrevented).toBe(true)
      expect(mobileChat.emitted('send')).toHaveLength(1)

      // Clicking the floating direct-send button forces direct send.
      await popover.trigger('click')
      expect(mobileChat.emitted('send')).toEqual([
        [{ imageIds: [], fileIds: [], newTask: true }],
        [{ imageIds: [], fileIds: [], direct: true }],
      ])
      expect(mobileChat.find('.send-queue-popover').exists()).toBe(false)

      // Tapping outside (e.g. composer textarea) closes the queue popover.
      await sendBtn.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 100, isPrimary: true })
      vi.advanceTimersByTime(460)
      await flushPromises()
      expect(mobileChat.find('button.send-queue-popover').exists()).toBe(true)
      mobileChat.get('textarea#chat-message').element.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }))
      await flushPromises()
      expect(mobileChat.find('button.send-queue-popover').exists()).toBe(false)

      // Long press when empty (stop mode) must not open queue popover.
      await mobileChat.setProps({ draft: '' })
      const stopBtn = mobileChat.get('button.send-button.is-stop')
      await stopBtn.trigger('pointerdown', { pointerType: 'touch', clientX: 100, clientY: 100, isPrimary: true })
      vi.advanceTimersByTime(500)
      await flushPromises()
      expect(mobileChat.find('.send-queue-popover').exists()).toBe(false)

      mobileChat.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('regenerates assistant replies in place without emitting resend or duplicating user messages', async () => {
    setCsrfProvider(() => 'csrf-regen')
    const fetchCalls: Array<{ url: string; method: string }> = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        fetchCalls.push({ url, method })
        return new Response(
          JSON.stringify({
            id: url.includes('/t2/') ? 't2' : 't3',
            bot_id: 'b1',
            goal: '111',
            kind: 'chat',
            state: 'queued',
            version: 3,
            run_id: '',
            message: '排队等待中',
            created_at: '2026-12-03T08:00:00Z',
            updated_at: '2026-12-03T08:01:00Z',
          }),
          { status: 202, headers: { 'Content-Type': 'application/json' } },
        )
      }),
    )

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
              task_id: 't-welcome',
              kind: 'chat',
              prompt: '',
              reply: '你好，我是主管！',
              state: 'succeeded',
              message: '已发送首条问候消息',
              created_at: '2026-12-03T08:00:00Z',
            },
            {
              id: 2,
              task_id: 't2',
              kind: 'chat',
              prompt: '111',
              reply: '我在。你是想测试一下，还是有事想让我帮忙？',
              state: 'succeeded',
              message: '已完成',
              created_at: '2026-12-03T08:01:00Z',
            },
            {
              id: 3,
              task_id: 't3',
              kind: 'chat',
              prompt: '',
              reply: '',
              state: 'failed',
              message: '模型服务暂时不可用',
              created_at: '2026-12-03T08:02:00Z',
              input_images: [
                {
                  id: 'img-only',
                  name: 'chart.png',
                  mime_type: 'image/png',
                  width: 320,
                  height: 240,
                  size: 4096,
                },
              ],
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    const retryButtons = wrapper.findAll('.assistant-actions button[aria-label="重新生成"]')
    expect(retryButtons).toHaveLength(3)
    expect(retryButtons[0]?.attributes('disabled')).toBeDefined()
    expect(retryButtons[1]?.attributes('disabled')).toBeUndefined()
    expect(retryButtons[2]?.attributes('disabled')).toBeUndefined()

    // Clicking quick action "重新生成" calls regenerate endpoint in place, NOT resend/messages POST.
    await retryButtons[1]!.trigger('click')
    await flushPromises()
    expect(fetchCalls).toEqual([{ url: '/api/bots/b1/messages/t2/regenerate', method: 'POST' }])
    expect(wrapper.emitted('resend')).toBeUndefined()
    expect(wrapper.emitted('refresh')).toHaveLength(1)

    // Clicking context menu "重新生成" also regenerates in place.
    const assistantGroups = wrapper.findAll('.message-hover-wrap.assistant')
    const mouseCtx = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })
    Object.defineProperty(mouseCtx, 'pointerType', { value: 'mouse' })
    assistantGroups[1]!.element.dispatchEvent(mouseCtx)
    await flushPromises()
    const menuRetry = wrapper.findAll('.context-menu button[role="menuitem"]').find((b) => b.text().includes('重新生成'))
    expect(menuRetry).toBeDefined()
    await menuRetry!.trigger('click')
    await flushPromises()
    expect(fetchCalls).toEqual([
      { url: '/api/bots/b1/messages/t2/regenerate', method: 'POST' },
      { url: '/api/bots/b1/messages/t2/regenerate', method: 'POST' },
    ])
    expect(wrapper.emitted('resend')).toBeUndefined()
    expect(wrapper.emitted('refresh')).toHaveLength(2)

    // Image-only failed turn without reply still allows in-place regeneration.
    await retryButtons[2]!.trigger('click')
    await flushPromises()
    expect(fetchCalls[2]).toEqual({ url: '/api/bots/b1/messages/t3/regenerate', method: 'POST' })

    // Busy bot disables regeneration.
    await wrapper.setProps({
      bot: {
        ...sampleBots[0]!,
        task: {
          id: 't2',
          bot_id: 'b1',
          goal: '111',
          kind: 'chat',
          state: 'running',
          version: 4,
          run_id: 'r2',
          message: '正在思考',
          created_at: '2026-12-03T08:01:00Z',
          updated_at: '2026-12-03T08:02:00Z',
        },
      },
    })
    for (const btn of wrapper.findAll('.assistant-actions button[aria-label="重新生成"]')) {
      expect(btn.attributes('disabled')).toBeDefined()
    }
    wrapper.unmount()
  })

  it('renders trailing queued messages in ChatPanel QueuedMessagesBar and handles send-now, edit-dequeue, and delete', async () => {
    setCsrfProvider(() => 'csrf-q-bot')
    const fetchCalls: Array<{ url: string; method: string }> = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        fetchCalls.push({ url, method })
        if (url.endsWith('/dequeue')) {
          return new Response(
            JSON.stringify({
              text: '排队编辑恢复的内容',
              quote: {
                text: '上文结论',
                role: 'assistant',
                sender_name: '产品策划',
                task_id: 't-run',
              },
              images: [
                {
                  id: 'img-q1',
                  name: 'mock.png',
                  mime_type: 'image/png',
                  width: 120,
                  height: 80,
                  size: 1024,
                },
              ],
              files: [
                {
                  id: 'file-q1',
                  name: 'spec.md',
                  mime_type: 'text/markdown',
                  size: 512,
                },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          )
        }
        if (url.endsWith('/send-now')) {
          return new Response(
            JSON.stringify({
              id: 'tq-1',
              bot_id: 'b1',
              goal: '第一条排队消息',
              kind: 'chat',
              state: 'running',
              version: 2,
              run_id: 'r-now',
              message: '正在思考',
              created_at: '2026-12-03T08:01:00Z',
              updated_at: '2026-12-03T08:02:00Z',
            }),
            { status: 202, headers: { 'Content-Type': 'application/json' } },
          )
        }
        return new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }),
    )

    const runningBot: Bot = {
      ...sampleBots[0]!,
      task: {
        id: 't-run',
        bot_id: 'b1',
        goal: '正在执行长任务',
        kind: 'chat',
        state: 'running',
        version: 1,
        run_id: 'r-run',
        message: '正在思考',
        created_at: '2026-12-03T08:00:00Z',
        updated_at: '2026-12-03T08:00:00Z',
      },
    }

    const wrapper = mount(ChatPanel, {
      attachTo: document.body,
      props: {
        bot: runningBot,
        bots: sampleBots,
        draft: '现有草稿',
        controlsActive: true,
        session: activeSession,
        taskState: (t) => (t?.state === 'queued' ? '排队中' : '运行中'),
        conversation: {
          id: 'b1',
          turns: [
            {
              id: 1,
              task_id: 't-mid-regen',
              kind: 'chat',
              prompt: '历史重新生成仍应保留在对话流',
              reply: '',
              state: 'queued',
              message: '排队等待中',
              created_at: '2026-12-03T07:58:00Z',
            },
            {
              id: 2,
              task_id: 't-run',
              kind: 'chat',
              prompt: '你随便进行一个一分钟的任务',
              reply: '',
              state: 'running',
              message: '正在思考',
              created_at: '2026-12-03T08:00:00Z',
            },
            {
              id: 3,
              task_id: 'tq-1',
              kind: 'chat',
              prompt: '第一条排队消息',
              reply: '',
              state: 'queued',
              message: '排队等待中',
              created_at: '2026-12-03T08:01:00Z',
              quote: {
                text: '引用内容',
                role: 'assistant',
                sender_name: '产品策划',
                task_id: 't-run',
              },
              input_images: [
                { id: 'img-1', name: 'a.png', mime_type: 'image/png', width: 100, height: 100, size: 100 },
              ],
            },
            {
              id: 4,
              task_id: 'tq-2',
              kind: 'chat',
              prompt: '第二条排队消息',
              reply: '',
              state: 'queued',
              message: '排队等待中',
              created_at: '2026-12-03T08:02:00Z',
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    // Trailing queued turns live in QueuedMessagesBar and stay out of chat-log bubbles;
    // mid-history queued turn stays in chat-log.
    const chatLogText = wrapper.get('.chat-log').text()
    expect(chatLogText).toContain('历史重新生成仍应保留在对话流')
    expect(chatLogText).not.toContain('第一条排队消息')
    expect(chatLogText).not.toContain('第二条排队消息')

    const queuedBar = wrapper.find('.queued-bar')
    expect(queuedBar.exists()).toBe(true)
    expect(queuedBar.find('.queued-bar-title').text()).toBe('排队消息')
    expect(queuedBar.find('.queued-bar-count').text()).toBe('2')
    expect(queuedBar.find('.queued-bar-subtitle').text()).toBe('当前任务完成后发送')
    expect(queuedBar.findAll('.queued-bar-item')).toHaveLength(2)
    expect(queuedBar.findAll('.queued-bar-tag').map((el) => el.text())).toEqual(['引用', '图片'])

    // Toggle collapse hides/shows list
    const listEl = queuedBar.get('.queued-bar-list').element as HTMLElement
    expect(listEl.style.display).not.toBe('none')
    await queuedBar.get('button.queued-bar-head').trigger('click')
    expect(listEl.style.display).toBe('none')
    await queuedBar.get('button.queued-bar-head').trigger('click')
    expect(listEl.style.display).not.toBe('none')

    // Send now triggers POST /send-now
    const firstItem = queuedBar.findAll('.queued-bar-item')[0]!
    await firstItem.get('button[aria-label="立即发送"]').trigger('click')
    await flushPromises()
    expect(fetchCalls[0]).toEqual({ url: '/api/bots/b1/messages/tq-1/send-now', method: 'POST' })
    expect(wrapper.emitted('refresh')).toHaveLength(1)

    // Delete calls DELETE /queued
    await firstItem.get('button[aria-label="删除排队消息"]').trigger('click')
    await flushPromises()
    expect(fetchCalls[1]).toEqual({ url: '/api/bots/b1/messages/tq-1/queued', method: 'DELETE' })
    expect(wrapper.emitted('refresh')).toHaveLength(2)

    // Edit when draft is non-empty opens ConfirmDialog first, then dequeues and restores media/quote/text
    await firstItem.get('button[aria-label="编辑排队消息"]').trigger('click')
    await flushPromises()
    expect(fetchCalls).toHaveLength(2)
    const confirmBtns = wrapper.findAll('dialog.confirm-dialog button')
    const confirmBtn = confirmBtns.find((b) => b.text().includes('替换并编辑'))
    expect(confirmBtn).toBeDefined()
    await confirmBtn!.trigger('click')
    await flushPromises()
    expect(fetchCalls[2]).toEqual({ url: '/api/bots/b1/messages/tq-1/dequeue', method: 'POST' })
    expect(wrapper.emitted('update:draft')?.some(([val]) => val === '排队编辑恢复的内容')).toBe(true)
    expect(wrapper.find('.quote-strip').text()).toContain('上文结论')
    expect(wrapper.findAll('.composer-image-chip')).toHaveLength(1)
    expect(wrapper.findAll('.composer-file-chip')).toHaveLength(1)
    expect(wrapper.emitted('refresh')).toHaveLength(3)

    // Single trailing queued turn without active session stays out of QueuedMessagesBar to avoid idle flicker
    wrapper.unmount()
    const idleQueuedChat = mount(ChatPanel, {
      props: {
        bot: sampleBots[0]!,
        bots: sampleBots,
        draft: '',
        controlsActive: true,
        session: activeSession,
        taskState: (t) => (t?.state === 'queued' ? '排队中' : '已完成'),
        conversation: {
          id: 'b1',
          turns: [
            {
              id: 1,
              task_id: 'tq-only',
              kind: 'chat',
              prompt: '单条排队等待 claim',
              reply: '',
              state: 'queued',
              message: '排队等待中',
              created_at: '2026-12-03T08:05:00Z',
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })
    expect(idleQueuedChat.find('.queued-bar').exists()).toBe(false)
    expect(idleQueuedChat.get('.chat-log').text()).toContain('单条排队等待 claim')
    idleQueuedChat.unmount()
  })

  it('supports Enter queueing, Ctrl+Enter direct send, and QueuedMessagesBar actions in GroupChatPanel', async () => {
    setCsrfProvider(() => 'csrf-q-group')
    const fetchCalls: Array<{ url: string; method: string }> = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        const method = init?.method ?? 'GET'
        fetchCalls.push({ url, method })
        if (url.endsWith('/dequeue')) {
          return new Response(
            JSON.stringify({
              text: '@技术架构 回到草稿里继续改',
              mentions: ['b2'],
              quote: {
                text: '架构评审意见',
                role: 'bot',
                sender_name: '技术架构',
                message_id: 9,
              },
              images: [],
              files: [
                {
                  id: 'file-g1',
                  name: 'design.pdf',
                  mime_type: 'application/pdf',
                  size: 2048,
                },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          )
        }
        return new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }),
    )

    const runningGroup: ChatGroup = {
      ...sampleGroup,
      active_run: {
        id: 'gr-run',
        group_id: 'g1',
        trigger_message_id: 10,
        state: 'running',
        current_round: 1,
        max_rounds: 3,
        bot_reply_count: 1,
        created_at: '2026-11-24T11:00:00Z',
        updated_at: '2026-11-24T11:00:05Z',
      },
    }

    const wrapper = mount(GroupChatPanel, {
      attachTo: document.body,
      props: {
        group: runningGroup,
        bots: sampleBots,
        draft: '群聊测试输入',
        controlsActive: true,
        session: activeSession,
        taskState: () => '运行中',
        conversation: {
          id: 'g1',
          group: runningGroup,
          messages: [
            {
              id: 10,
              group_id: 'g1',
              sender_type: 'user',
              body: '正在讨论的主题',
              state: 'succeeded',
              created_at: '2026-11-24T11:00:00Z',
            },
            {
              id: 11,
              group_id: 'g1',
              sender_type: 'user',
              body: '第一条群聊排队',
              state: 'queued',
              created_at: '2026-11-24T11:01:00Z',
              quote: {
                text: '正在讨论的主题',
                role: 'user',
                sender_name: '我',
                message_id: 10,
              },
            },
          ],
        },
      },
      global: { stubs: { Teleport: true } },
    })

    const textarea = wrapper.get('textarea#group-chat-message')
    await textarea.trigger('keydown', { key: 'Enter' })
    await textarea.trigger('keydown', { key: 'Enter', ctrlKey: true })
    expect(wrapper.emitted('send')).toEqual([
      [{ mentions: [], imageIds: [], fileIds: [], newTask: true }],
      [{ mentions: [], imageIds: [], fileIds: [], direct: true }],
    ])

    // Queued message hidden from chat log and shown in QueuedMessagesBar
    const groupLogText = wrapper.get('.chat-log').text()
    expect(groupLogText).toContain('正在讨论的主题')
    expect(groupLogText).not.toContain('第一条群聊排队')

    const queuedBar = wrapper.find('.queued-bar')
    expect(queuedBar.exists()).toBe(true)
    expect(queuedBar.find('.queued-bar-subtitle').text()).toBe('当前讨论完成后发送')
    expect(queuedBar.find('.queued-bar-tag').text()).toBe('引用')

    // Send now, delete, edit (dequeue + restore mention/quote/file)
    await queuedBar.get('button[aria-label="立即发送"]').trigger('click')
    await flushPromises()
    expect(fetchCalls[0]).toEqual({ url: '/api/groups/g1/messages/11/send-now', method: 'POST' })

    await queuedBar.get('button[aria-label="删除排队消息"]').trigger('click')
    await flushPromises()
    expect(fetchCalls[1]).toEqual({ url: '/api/groups/g1/messages/11/queued', method: 'DELETE' })

    await queuedBar.get('button[aria-label="编辑排队消息"]').trigger('click')
    await flushPromises()
    const confirmBtn = wrapper.findAll('dialog.confirm-dialog button').find((b) => b.text().includes('替换并编辑'))
    expect(confirmBtn).toBeDefined()
    await confirmBtn!.trigger('click')
    await flushPromises()
    expect(fetchCalls[2]).toEqual({ url: '/api/groups/g1/messages/11/dequeue', method: 'POST' })
    expect(wrapper.find('.quote-strip').text()).toContain('架构评审意见')

    // Verify restored mention id survives re-submission
    await wrapper.setProps({ draft: '@技术架构 回到草稿里继续改' })
    await wrapper.get('form.chat-compose').trigger('submit')
    const sent = wrapper.emitted('send')
    expect(sent?.[2]?.[0]).toMatchObject({
      mentions: ['b2'],
      fileIds: ['file-g1'],
      newTask: true,
    })

    // When active_run is absent (stopped), subtitle guides user cleanly
    await wrapper.setProps({
      group: sampleGroup,
      conversation: {
        id: 'g1',
        group: sampleGroup,
        messages: [
          {
            id: 10,
            group_id: 'g1',
            sender_type: 'user',
            body: '正在讨论的主题',
            state: 'succeeded',
            created_at: '2026-11-24T11:00:00Z',
          },
          {
            id: 11,
            group_id: 'g1',
            sender_type: 'user',
            body: '第一条群聊排队',
            state: 'queued',
            created_at: '2026-11-24T11:01:00Z',
          },
        ],
      },
    })
    expect(wrapper.find('.queued-bar-subtitle').text()).toBe('讨论已暂停，可点击右侧按钮立即发送')
    wrapper.unmount()
  })

  it('supports uploading and resetting custom group avatar in GroupFormDialog and renders it across group views', async () => {
    const groupImgId = 'c'.repeat(48)
    setCsrfProvider(() => 'csrf-grp')
    const createUrlSpy = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:grp-avatar')
    const revokeUrlSpy = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          id: groupImgId,
          name: 'team.png',
          mime_type: 'image/png',
          width: 64,
          height: 64,
          size: 128,
        }),
        { status: 201 },
      ),
    )
    vi.stubGlobal('fetch', fetchMock)

    try {
      const dialogWrapper = mount(GroupFormDialog, {
        props: {
          bots: sampleBots,
          editing: true,
          saving: false,
          error: '',
          name: '视觉组',
          topic: '群聊头像验证',
          mode: 'discuss',
          memberIds: ['b1', 'b2'],
          avatarImageId: '',
        },
      })

      const file = new File([new Uint8Array([137, 80, 78, 71])], 'team.png', { type: 'image/png' })
      const input = dialogWrapper.find('.group-avatar-field input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
      await input.trigger('change')
      await flushPromises()

      expect(fetchMock).toHaveBeenCalledTimes(1)
      expect(String(fetchMock.mock.calls[0]?.[0])).toContain('/api/avatars?name=team.png')
      expect(dialogWrapper.emitted('update:avatarImageId')?.at(-1)).toEqual([groupImgId])

      await dialogWrapper.setProps({ avatarImageId: groupImgId })
      expect(dialogWrapper.find('.group-avatar-preview-box img').attributes('src')).toBe(
        `/api/avatars/${groupImgId}`,
      )

      const resetBtn = dialogWrapper
        .findAll('.group-avatar-actions button')
        .find((b) => b.text().includes('恢复默认'))
      expect(resetBtn).toBeTruthy()
      await resetBtn!.trigger('click')
      expect(dialogWrapper.emitted('update:avatarImageId')?.at(-1)).toEqual([''])
      dialogWrapper.unmount()

      const customGroup: ChatGroup = { ...sampleGroup, avatar_image_id: groupImgId }
      const noopMenu = vi.fn()
      const sidebar = mount(BotSidebar, {
        props: {
          bots: sampleBots,
          filteredBots: sampleBots,
          activeBot: '',
          groups: [customGroup],
          filteredGroups: [customGroup],
          activeGroup: customGroup.id,
          activeMode: 'group',
          search: '',
          globalPage: 'chat',
          canManageSettings: true,
          status: '已同步',
          updated: '刚刚',
          syncError: '',
          view: 'dashboard',
          locking: false,
          getMenuItems: () => [],
          onMenuOpen: noopMenu,
          onMenuKeyboard: noopMenu,
          onMenuPressStart: noopMenu,
          onMenuMove: noopMenu,
          onMenuCancel: noopMenu,
          onMenuClick: () => true,
        },
      })
      expect(sidebar.find('.group-row .group-avatar-custom > img').attributes('src')).toBe(
        `/api/avatars/${groupImgId}`,
      )
      sidebar.unmount()

      const inspector = mount(GroupInspector, {
        props: {
          group: customGroup,
          bots: sampleBots,
          selectedMemberId: 'b1',
        },
      })
      expect(inspector.find('.group-inspector-avatar > img').attributes('src')).toBe(
        `/api/avatars/${groupImgId}`,
      )
      inspector.unmount()

      const gPanel = mount(GroupChatPanel, {
        props: {
          group: customGroup,
          bots: sampleBots,
          draft: '',
          conversation: { id: customGroup.id, group: customGroup, messages: [] },
          session: activeSession,
          taskState: () => '已完成',
        },
        global: { stubs: { Teleport: true } },
      })
      expect(gPanel.find('.group-empty-custom-avatar > img').attributes('src')).toBe(
        `/api/avatars/${groupImgId}`,
      )
      gPanel.unmount()
    } finally {
      createUrlSpy.mockRestore()
      revokeUrlSpy.mockRestore()
      setCsrfProvider(() => undefined)
      vi.unstubAllGlobals()
    }
  })
})
