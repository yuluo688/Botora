import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ApplicationSettings from '@/components/settings/ApplicationSettings.vue'
import { setCsrfProvider } from '@/api/client'
import { resetThemeForTest } from '@/composables/useTheme'
import {
  analyzeEndpoint,
  formatContextWindowHint,
} from '@/utils/settings'
import type { AppSettings, SessionInfo } from '@/types'

const sampleSession: SessionInfo = {
  csrf: 'token-123',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

function makeSettingsResponse(settings: AppSettings, session = sampleSession, notice = '') {
  return new Response(
    JSON.stringify({
      settings,
      session,
      notice,
      https: false,
      linux: false,
    }),
    { status: 200 },
  )
}

describe('settings utilities', () => {
  it('analyzes endpoints accurately for both protocols', () => {
    const baseResponses = analyzeEndpoint('https://api.example.com/v1', 'responses')
    expect(baseResponses.status).toBe('will_normalize')
    expect(baseResponses.normalized).toBe('https://api.example.com/v1/responses')

    const baseChat = analyzeEndpoint('https://api.example.com/v1/', 'chat_completions')
    expect(baseChat.status).toBe('will_normalize')
    expect(baseChat.normalized).toBe('https://api.example.com/v1/chat/completions')

    const baseAnth = analyzeEndpoint('https://api.anthropic.com', 'anthropic')
    expect(baseAnth.status).toBe('will_normalize')
    expect(baseAnth.normalized).toBe('https://api.anthropic.com/v1/messages')

    const exactAnth = analyzeEndpoint('https://api.anthropic.com/v1/messages', 'anthropic')
    expect(exactAnth.status).toBe('exact')

    const baseGem = analyzeEndpoint('https://generativelanguage.googleapis.com', 'gemini')
    expect(baseGem.status).toBe('will_normalize')
    expect(baseGem.normalized).toBe('https://generativelanguage.googleapis.com/v1beta')

    const exactGem = analyzeEndpoint('https://generativelanguage.googleapis.com/v1beta', 'gemini')
    expect(exactGem.status).toBe('exact')

    const mismatch = analyzeEndpoint('https://api.example.com/v1/responses', 'chat_completions')
    expect(mismatch.status).toBe('protocol_mismatch')
    expect(mismatch.suggestedEndpoint).toBe('https://api.example.com/v1/chat/completions')

    const loopbackHttp = analyzeEndpoint('http://127.0.0.1:8080/v1', 'responses')
    expect(loopbackHttp.status).toBe('will_normalize')

    const localhostHttp = analyzeEndpoint('http://localhost:8080/v1', 'responses')
    expect(localhostHttp.status).toBe('invalid')

    const withQuery = analyzeEndpoint('https://api.example.com/v1?foo=1', 'responses')
    expect(withQuery.status).toBe('invalid')
  })

  it('formats context window hints', () => {
    expect(formatContextWindowHint(0)).toContain('默认值')
    expect(formatContextWindowHint(131072)).toBe('约 128K tokens')
    expect(formatContextWindowHint(1048576)).toBe('约 1M tokens')
  })
})

describe('ApplicationSettings component (V3 list-first multi-provider)', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    window.localStorage.clear()
    delete document.documentElement.dataset.theme
    resetThemeForTest()
    vi.unstubAllGlobals()
  })

  it('allows switching appearance theme between system, light, and dark in system tab', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => makeSettingsResponse({ revision: 0 })))
    const wrapper = mount(ApplicationSettings, { props: { session: sampleSession, initialTab: 'system' } })
    await flushPromises()

    const themeSelect = wrapper.get<HTMLSelectElement>('#system-theme')
    expect(themeSelect.element.value).toBe('system')

    await themeSelect.setValue('light')
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(window.localStorage.getItem('botora.theme')).toBe('light')

    await themeSelect.setValue('dark')
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(window.localStorage.getItem('botora.theme')).toBe('dark')

    await themeSelect.setValue('system')
    expect(document.documentElement.dataset.theme).toBeUndefined()
    expect(window.localStorage.getItem('botora.theme')).toBeNull()
    wrapper.unmount()
  })

  it('applies system toggles immediately and keeps the saved state on failure', async () => {
    let settings: AppSettings = { revision: 0 }
    const fetchMock = vi.fn(async (_path: string, init?: RequestInit) => {
      if (init?.method === 'PUT') {
        const next = JSON.parse(init.body as string) as AppSettings
        expect(next.revision).toBe(settings.revision)
        if (next.auto_start === false) {
          return new Response(JSON.stringify({ message: '无法更新开机启动设置' }), { status: 500 })
        }
        settings = { ...next, revision: next.revision + 1 }
      }
      return new Response(JSON.stringify({
        settings,
        session: { ...sampleSession, token_usage_enabled: settings.token_usage_enabled ?? true },
        auto_start_supported: true,
      }), { status: 200 })
    })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(ApplicationSettings, { props: { session: sampleSession, initialTab: 'system' } })
    await flushPromises()

    const startup = wrapper.get<HTMLInputElement>('#system-auto_start')
    const usage = wrapper.get<HTMLInputElement>('#system-token_usage_enabled')
    const logging = wrapper.get<HTMLInputElement>('#system-system_log_enabled')
    const download = 'a[download="botora.log"]'
    expect(startup.element.checked).toBe(true)
    expect(usage.element.checked).toBe(true)
    expect(logging.element.checked).toBe(false)
    expect(wrapper.find(download).exists()).toBe(false)

    await usage.setValue(false)
    await flushPromises()
    expect(usage.element.checked).toBe(false)
    expect(wrapper.emitted('session')?.[0]?.[0]).toMatchObject({ token_usage_enabled: false })

    await logging.setValue(true)
    await flushPromises()
    expect(settings).toMatchObject({ revision: 2, token_usage_enabled: false, system_log_enabled: true })
    expect(wrapper.get(download).attributes('href')).toBe('/api/settings/system-log')

    await startup.setValue(false)
    await flushPromises()
    expect(startup.element.checked).toBe(true)
    expect(wrapper.get('[aria-label="系统管理"] [role="alert"]').text()).toBe('无法更新开机启动设置')
    wrapper.unmount()
  })

  it('shows a settings notice while keeping model configuration available', async () => {
    const notice = '无法读取已保存的应用设置，请重新配置模型 API 和其他所需设置。'
    vi.stubGlobal('fetch', vi.fn(async () => makeSettingsResponse({ revision: 0 }, sampleSession, notice)))
    const wrapper = mount(ApplicationSettings, { props: { session: sampleSession } })
    await flushPromises()
    expect(wrapper.get('.app-settings-panel [role="status"]').text()).toBe(notice)
    await wrapper.get('#add-provider-btn').trigger('click')
    expect(wrapper.find('#model-endpoint').exists()).toBe(true)
    wrapper.unmount()
  })

  it('opens on list view, supports dirty guard on default switch, and reverts cleanly', async () => {
    setCsrfProvider(() => 'csrf-abc')
    const initialSettings: AppSettings = {
      revision: 1,
      providers: [
        {
          id: 'p1',
          name: 'OpenAI',
          protocol: 'responses',
          endpoint: 'https://api.example.com/v1/responses',
          has_key: true,
          models: [{ id: 'gpt-4.1' }, { id: 'gpt-5.4' }],
        },
      ],
      default_provider_id: 'p1',
      default_model_id: 'gpt-4.1',
      use_default_for_unspecified: true,
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => makeSettingsResponse(initialSettings)),
    )

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    expect(wrapper.find('.app-settings').text()).not.toMatch(
      /诊断|预设公开网站|X 发布|GitHub|工作区工具|隔离编辑器/,
    )
    expect(wrapper.find('#add-provider-btn').exists()).toBe(true)
    expect(wrapper.text()).toContain('OpenAI')
    expect(wrapper.text()).toContain('gpt-4.1')
    expect(wrapper.text()).toContain('gpt-5.4')

    // Clean close emits immediately
    await wrapper.find('[aria-label="关闭应用设置"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    wrapper.unmount()

    // Remount and test dirty guard after changing global default
    const dirtyWrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    const setDefaultBtn = dirtyWrapper.findAll('.provider-model-ops .text-button')[0]
    await setDefaultBtn.trigger('click')
    expect(dirtyWrapper.find('.settings-dirty-badge').exists()).toBe(true)

    await dirtyWrapper.find('[aria-label="关闭应用设置"]').trigger('click')
    expect(dirtyWrapper.emitted('close')).toBeUndefined()
    expect(document.querySelector('.confirm-dialog h2')?.textContent).toBe('放弃未保存的设置？')

    document.querySelector<HTMLButtonElement>('.confirm-dialog footer button:first-child')?.click()
    await flushPromises()
    expect(document.querySelector('.confirm-dialog')).toBeNull()

    await dirtyWrapper.find('.settings-footer-actions button:not(#save-app-settings)').trigger('click')
    expect(dirtyWrapper.find('.settings-dirty-badge').exists()).toBe(false)

    await dirtyWrapper.find('[aria-label="关闭应用设置"]').trigger('click')
    expect(dirtyWrapper.emitted('close')).toHaveLength(1)
    dirtyWrapper.unmount()
  })

  it('adds a provider via V3-08 subpage with probe, mismatch quick fix, and context presets', async () => {
    setCsrfProvider(() => 'csrf-abc')
    const savedBodies: AppSettings[] = []
    const existing: AppSettings = {
      revision: 3,
      providers: [
        {
          id: 'p1',
          name: 'OpenAI',
          protocol: 'responses',
          endpoint: 'https://api.example.com/v1/responses',
          has_key: true,
          models: [{ id: 'gpt-4o' }],
        },
      ],
      default_provider_id: 'p1',
      default_model_id: 'gpt-4o',
    }

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.endsWith('/settings/provider/test') && init?.method === 'POST') {
          return new Response(
            JSON.stringify({
              ok: true,
              normalized_endpoint: 'https://api.deepseek.com/v1/chat/completions',
              models: ['deepseek-chat', 'deepseek-reasoner'],
              latency_ms: 42,
            }),
            { status: 200 },
          )
        }
        if (init?.method === 'PUT') {
          const payload = JSON.parse(String(init.body)) as AppSettings
          savedBodies.push(payload)
          return makeSettingsResponse({
            ...payload,
            revision: 4,
          })
        }
        return makeSettingsResponse(existing)
      }),
    )

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    await wrapper.find('#add-provider-btn').trigger('click')
    expect(wrapper.find('#model-protocol').exists()).toBe(true)
    expect(wrapper.find('.settings-dirty-badge').exists()).toBe(false)

    await wrapper.find('#provider-name').setValue('DeepSeek')
    expect(wrapper.find('.settings-dirty-badge').exists()).toBe(true)
    await wrapper.find('#model-endpoint').setValue('https://api.deepseek.com/v1/responses')
    await wrapper.find('#model-protocol').setValue('chat_completions')
    expect(wrapper.find('.settings-field-help .warn').text()).toContain('不匹配')
    await wrapper.find('.settings-field-help button').trigger('click')
    expect((wrapper.find('#model-endpoint').element as HTMLInputElement).value).toBe(
      'https://api.deepseek.com/v1/chat/completions',
    )

    const keyInput = wrapper.find('#model-key')
    expect(keyInput.attributes('type')).toBe('password')
    await wrapper.find('.input-visibility-btn').trigger('click')
    expect(keyInput.attributes('type')).toBe('text')
    await keyInput.setValue('sk-deepseek-test')

    // Probe models
    await wrapper.find('.provider-probe-btn').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('连接成功')
    expect(wrapper.text()).toContain('42 ms')
    expect(wrapper.text()).toContain('deepseek-chat')
    expect(wrapper.text()).toContain('deepseek-reasoner')

    // Select second model as well
    const checkboxes = wrapper.findAll('.provider-check-pill input')
    expect(checkboxes).toHaveLength(2)
    await checkboxes[1].setValue(true)

    // Reasoning effort is no longer configured in Settings (moved to chat page)
    expect(wrapper.find('#model-effort').exists()).toBe(false)

    // Apply 128K context window preset
    const preset128k = wrapper.findAll('.preset-chip').find((b) => b.text() === '128K')
    await preset128k?.trigger('click')
    expect((wrapper.find('#model-window').element as HTMLInputElement).value).toBe('131072')

    await wrapper.find('form.settings-model').trigger('submit')
    await flushPromises()

    expect(savedBodies).toHaveLength(1)
    expect(savedBodies[0].providers).toHaveLength(2)
    const added = savedBodies[0].providers![1]
    expect(added.name).toBe('DeepSeek')
    expect(added.protocol).toBe('chat_completions')
    expect(added.api_key).toBe('sk-deepseek-test')
    expect(added.models.map((m) => m.id)).toEqual(['deepseek-chat', 'deepseek-reasoner'])
    expect(added.models[0].context_tokens).toBe(131072)
    expect(added.models[0].reasoning_effort || '').toBe('')

    expect(wrapper.find('.settings-notice').text()).toContain('已保存')
    expect(wrapper.find('#add-provider-btn').exists()).toBe(true)
    wrapper.unmount()
  })

  it('switches to password tab cleanly while preserving edits and validates passwords', async () => {
    setCsrfProvider(() => 'csrf-abc')
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.endsWith('/password') && init?.method === 'PUT') {
        return new Response(
          JSON.stringify({ ...sampleSession, csrf: 'rotated-456' }),
          { status: 200 },
        )
      }
      return makeSettingsResponse({ revision: 1 })
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    const navButtons = wrapper.findAll('.app-settings-nav button')
    const passwordBtn = navButtons.find((b) => b.text().includes('管理员密码'))
    await passwordBtn!.trigger('click')
    expect(wrapper.find('form.password-settings').isVisible()).toBe(true)

    await wrapper.find('#current-password').setValue('old-password-1234')
    expect(wrapper.find('.settings-dirty-badge').exists()).toBe(true)
    await wrapper.get('form.password-settings .settings-footer-actions button[type="button"]').trigger('click')
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(document.querySelector('.confirm-dialog h2')?.textContent).toBe('放弃未保存的设置？')
    document.querySelector<HTMLButtonElement>('.confirm-dialog footer button:first-child')?.click()
    await flushPromises()

    await wrapper.find('#next-password').setValue('short')
    await wrapper.find('#confirm-next-password').setValue('short')
    await wrapper.find('form.password-settings').trigger('submit')
    expect(wrapper.find('form.password-settings [role="alert"]').text()).toContain('至少需要 8 位')
    expect(fetchMock).toHaveBeenCalledTimes(1)

    await wrapper.find('#next-password').setValue('Abcdef12')
    await wrapper.find('#confirm-next-password').setValue('Abcdef12')
    expect(wrapper.find('#next-password-requirements').text()).toContain('还需包含符号')
    await wrapper.find('form.password-settings').trigger('submit')
    expect(fetchMock).toHaveBeenCalledTimes(1)

    await wrapper.find('#next-password').setValue('Update1!')
    await wrapper.find('#confirm-next-password').setValue('Update1!')
    await wrapper.find('form.password-settings').trigger('submit')
    await flushPromises()

    expect(wrapper.find('form.password-settings .settings-notice').text()).toContain('密码已更新')
    expect(wrapper.emitted('session')?.[0]?.[0]).toMatchObject({ csrf: 'rotated-456' })
    expect(wrapper.find('.settings-dirty-badge').exists()).toBe(false)
    wrapper.unmount()
  })

  it('supports MCP server creation/testing and Skill CRUD tabs', async () => {
    setCsrfProvider(() => 'csrf-abc')
    const savedBodies: AppSettings[] = []
    let skillsState = [
      {
        id: 'weekly-report',
        name: 'weekly-report',
        description: '周报规范',
        enabled: true,
        content: '# 规范\n1. 先总结',
      },
    ]

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.endsWith('/settings/mcp/test') && init?.method === 'POST') {
          return new Response(
            JSON.stringify({
              ok: true,
              tools: [{ name: 'ping', safe_name: 'mcp__test__ping', description: 'Ping' }],
              latency_ms: 15,
            }),
            { status: 200 },
          )
        }
        if (url.endsWith('/settings') && init?.method === 'PUT') {
          const payload = JSON.parse(String(init.body)) as AppSettings
          savedBodies.push(payload)
          return makeSettingsResponse({ ...payload, revision: 2 })
        }
        if (url.endsWith('/skills') && (!init?.method || init.method === 'GET')) {
          return new Response(JSON.stringify({ skills: skillsState }), { status: 200 })
        }
        if (url.includes('/skills/') && init?.method === 'PUT') {
          const saved = JSON.parse(String(init.body))
          skillsState = [...skillsState.filter((s) => s.id !== saved.id), saved]
          return new Response(JSON.stringify(saved), { status: 200 })
        }
        return makeSettingsResponse({ revision: 1, mcp_servers: [] })
      }),
    )

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    const mcpTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('MCP 服务'))
    await mcpTabBtn!.trigger('click')
    await wrapper.find('#add-mcp-btn').trigger('click')
    await wrapper.find('#mcp-name').setValue('本地服务')
    await wrapper.find('#mcp-url').setValue('http://127.0.0.1:3000/mcp')
    await wrapper.find('.provider-probe-btn').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('ping')

    const saveMcpBtn = wrapper.findAll('button').find((b) => b.text().includes('保存服务'))
    await saveMcpBtn!.trigger('click')
    await flushPromises()
    expect(savedBodies).toHaveLength(1)
    expect(savedBodies[0].mcp_servers?.[0]?.name).toBe('本地服务')

    const skillTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('Skill 技能'))
    await skillTabBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('weekly-report')

    const vaultTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('保管库'))
    expect(vaultTabBtn).toBeDefined()
    expect(wrapper.findAll('.app-settings-nav button').some((b) => b.text().includes('密码库'))).toBe(false)
    await vaultTabBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.find('section[aria-label="保管库"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('renders as a full page on mobile without dialog chrome and handles subpage back & leave guard', async () => {
    setCsrfProvider(() => 'csrf-abc')
    const initialSettings: AppSettings = {
      revision: 1,
      providers: [
        {
          id: 'p1',
          name: 'OpenAI',
          protocol: 'responses',
          endpoint: 'https://api.example.com/v1/responses',
          has_key: true,
          models: [{ id: 'gpt-4.1' }, { id: 'gpt-5.4' }],
        },
      ],
      default_provider_id: 'p1',
      default_model_id: 'gpt-4.1',
      use_default_for_unspecified: true,
      mcp_servers: [],
    }
    vi.stubGlobal('fetch', vi.fn(async () => makeSettingsResponse(initialSettings)))

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession, page: true },
      attachTo: document.body,
    })
    await flushPromises()

    expect(wrapper.find('dialog.app-settings').exists()).toBe(false)
    const pageEl = wrapper.get('section.app-settings-page')
    expect(pageEl.classes()).toContain('global-hub')
    expect(wrapper.find('.app-settings-page-head button').exists()).toBe(false)
    expect(wrapper.find('[aria-label="关闭应用设置"]').exists()).toBe(false)
    expect(wrapper.find('.settings-footer-actions').text()).not.toContain('关闭')

    // Subpage back returns to list without closing settings
    await wrapper.find('#add-provider-btn').trigger('click')
    expect(wrapper.get('#app-settings-title').text()).toBe('添加提供商与模型')
    expect(wrapper.find('.app-settings-nav').exists()).toBe(false)
    expect((wrapper.vm as unknown as { isSubpage: boolean }).isSubpage).toBe(true)
    await wrapper.get('.app-settings-page-head [aria-label="返回设置列表"]').trigger('click')
    expect(wrapper.get('#app-settings-title').text()).toBe('应用设置')
    expect((wrapper.vm as unknown as { isSubpage: boolean }).isSubpage).toBe(false)
    expect(wrapper.emitted('close')).toBeUndefined()

    // MCP list hides redundant "完成" footer in page mode
    const mcpTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('MCP 服务'))
    await mcpTabBtn!.trigger('click')
    expect(wrapper.find('section[aria-label="MCP 服务"] .settings-footer').exists()).toBe(false)

    // Back to model tab, make dirty, test requestLeave confirmation
    const modelTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('模型配置'))
    await modelTabBtn!.trigger('click')
    await wrapper.findAll('.provider-model-ops .text-button')[0].trigger('click')
    expect(wrapper.find('.settings-dirty-badge').exists()).toBe(true)

    const leaveSpy = vi.fn()
    ;(wrapper.vm as unknown as { requestLeave: (cb?: () => void) => void }).requestLeave(leaveSpy)
    await flushPromises()
    expect(leaveSpy).not.toHaveBeenCalled()
    expect(document.querySelector('.confirm-dialog h2')?.textContent).toBe('放弃未保存的设置？')

    document.querySelector<HTMLButtonElement>('.confirm-dialog .danger-button')?.click()
    await flushPromises()
    expect(leaveSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('close')).toBeUndefined()

    wrapper.unmount()

    const chatReturnWrapper = mount(ApplicationSettings, {
      props: { session: sampleSession, page: true, canReturn: true },
      attachTo: document.body,
    })
    await flushPromises()
    await chatReturnWrapper.get('.app-settings-page-head [aria-label="返回对话"]').trigger('click')
    expect(chatReturnWrapper.emitted('close')).toHaveLength(1)
    chatReturnWrapper.unmount()
  })
})
