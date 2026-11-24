import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import { setCsrfProvider } from '@/api/client'
import { formatTaskState } from '@/utils/format'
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
    await wrapper.find('.suggestions button').trigger('click')
    expect(wrapper.emitted('update:draft')?.[0]?.[0]).toContain('起草')

    await wrapper.setProps({ draft: '帮我查一下今天的天气' })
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
    expect(wrapper.find('.sidebar-foot').text()).toContain('本机工作区')
  })
})
