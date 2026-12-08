import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { setCsrfProvider } from '@/api/client'
import BotModelControl from '@/components/chat/BotModelControl.vue'
import BotTurnBody from '@/components/chat/BotTurnBody.vue'
import TokenUsageView from '@/components/global/TokenUsageView.vue'
import ApplicationSettings from '@/components/settings/ApplicationSettings.vue'
import { resetLocaleForTest } from '@/composables/useLocale'
import type { AppSettings, ChatGPTOAuthState, SessionInfo } from '@/types'

const sampleSession: SessionInfo = {
  csrf: 'token-123',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

function baseOAuthState(overrides: Partial<ChatGPTOAuthState> = {}): ChatGPTOAuthState {
  return {
    ext_agent_host_id: 'urn:ietf:params:oauth:jwk-thumbprint:sha-256:host123',
    welcome_acked: false,
    usage_manage_url: 'https://chatgpt.com/settings/usage',
    desktop_browser_supported: true,
    loopback_request: true,
    can_start_oauth: true,
    accounts: [],
    ...overrides,
  }
}

describe('ChatGPT OAuth integration & i18n UI', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    window.localStorage.clear()
    resetLocaleForTest()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('completes welcome ack, dynamic client OAuth flow, model sync, and saves chatgpt_oauth provider', async () => {
    setCsrfProvider(() => 'csrf-xyz')
    vi.useFakeTimers()

    let oauthState = baseOAuthState()
    const savedBodies: AppSettings[] = []
    let settings: AppSettings = { revision: 1, providers: [] }

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.endsWith('/settings') && (!init?.method || init.method === 'GET')) {
        return new Response(JSON.stringify({ settings, session: sampleSession, chatgpt_oauth: oauthState }), { status: 200 })
      }
      if (url.endsWith('/settings/chatgpt-oauth/welcome-ack') && init?.method === 'POST') {
        oauthState = { ...oauthState, welcome_acked: true }
        return new Response(JSON.stringify(oauthState), { status: 200 })
      }
      if (url.endsWith('/settings/chatgpt-oauth/flows') && init?.method === 'POST') {
        oauthState = {
          ...oauthState,
          accounts: [
            {
              id: 'cgo_1',
              label: 'Pro Account',
              issuer: 'https://auth.openai.com',
              subject: 'sub-1',
              email: 'pro@example.com',
              client_id: 'oaiapp_1',
              has_refresh_token: true,
              plan_usage_enabled: true,
              status: 'connected',
            },
          ],
        }
        return new Response(
          JSON.stringify({
            flow_id: 'flow_1',
            mode: 'new_account',
            redirect_uri: 'http://127.0.0.1:1455/auth/callback',
            authorize_url: 'https://auth.openai.com/api/accounts/authorize?client_id=dynamic_agent_client',
            browser_opened: true,
            manual_required: false,
            status: 'pending',
            expires_at: '2026-12-04T19:30:00Z',
          }),
          { status: 200 },
        )
      }
      if (url.endsWith('/settings/chatgpt-oauth/flows/flow_1')) {
        return new Response(
          JSON.stringify({
            flow_id: 'flow_1',
            mode: 'new_account',
            redirect_uri: 'http://127.0.0.1:1455/auth/callback',
            browser_opened: true,
            manual_required: false,
            status: 'completed',
            account: oauthState.accounts[0],
            expires_at: '2026-12-04T19:30:00Z',
          }),
          { status: 200 },
        )
      }
      if (url.endsWith('/settings/chatgpt-oauth')) {
        return new Response(JSON.stringify(oauthState), { status: 200 })
      }
      if (url.endsWith('/settings/chatgpt-oauth/accounts/cgo_1/models') && init?.method === 'POST') {
        const models = [
          { id: 'gpt-5.3-codex', display_name: 'GPT-5.3 Codex' },
          { id: 'gpt-5.2', display_name: 'GPT-5.2' },
        ]
        oauthState = {
          ...oauthState,
          accounts: [{ ...oauthState.accounts[0], cached_models: models }],
        }
        return new Response(
          JSON.stringify({ ok: true, account: oauthState.accounts[0], models, latency_ms: 88 }),
          { status: 200 },
        )
      }
      if (url.endsWith('/settings') && init?.method === 'PUT') {
        const payload = JSON.parse(String(init.body)) as AppSettings
        savedBodies.push(payload)
        settings = { ...payload, revision: payload.revision + 1 }
        return new Response(JSON.stringify({ settings, session: sampleSession, chatgpt_oauth: oauthState }), { status: 200 })
      }
      return new Response('{}', { status: 404 })
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    await wrapper.get('#add-provider-btn').trigger('click')
    const authButtons = wrapper.findAll('.auth-type-switch button')
    expect(authButtons).toHaveLength(2)
    await authButtons[1].trigger('click')

    // API key input should be hidden; official Responses endpoint and SIWC button visible.
    expect(wrapper.find('#model-key').exists()).toBe(false)
    expect(wrapper.text()).toContain('https://api.openai.com/v1/responses')
    const siwcBtn = wrapper.get('[data-oai-siwc-button]')
    await siwcBtn.trigger('click')

    // First-time welcome modal appears and acknowledges before flow starts.
    expect(wrapper.find('.chatgpt-welcome-card').exists()).toBe(true)
    await wrapper.get('.chatgpt-welcome-actions button.accent').trigger('click')
    await flushPromises()

    // Flow polling completes on tick and discovers models dynamically.
    await vi.advanceTimersByTimeAsync(1100)
    await flushPromises()

    expect(wrapper.text()).toContain('GPT-5.3 Codex (gpt-5.3-codex)')
    expect(wrapper.text()).toContain('GPT-5.2 (gpt-5.2)')

    await wrapper.find('form.settings-model').trigger('submit')
    await flushPromises()

    expect(savedBodies).toHaveLength(1)
    expect(savedBodies[0].providers?.[0]).toMatchObject({
      auth_type: 'chatgpt_oauth',
      oauth_account_id: 'cgo_1',
      protocol: 'responses',
      endpoint: 'https://api.openai.com/v1/responses',
      api_key: '',
    })
    expect(savedBodies[0].providers?.[0].models.map((m) => m.id)).toEqual(['gpt-5.3-codex'])
    wrapper.unmount()
  })

  it('supports remote OAuth login via callback URL paste, locale switching, and legacy block banner', async () => {
    setCsrfProvider(() => 'csrf-remote')
    let oauthState = baseOAuthState({
      welcome_acked: true,
      desktop_browser_supported: false,
      loopback_request: false,
      can_start_oauth: true,
    })
    let callbackPayload: { callback_url?: string } | null = null

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.endsWith('/settings') && (!init?.method || init.method === 'GET')) {
          return new Response(JSON.stringify({ settings: { revision: 0 }, session: sampleSession, chatgpt_oauth: oauthState }), { status: 200 })
        }
        if (url.endsWith('/locale') && init?.method === 'PUT') {
          return new Response(JSON.stringify({ locale: 'en', resolved: 'en' }), { status: 200 })
        }
        if (url.endsWith('/settings/chatgpt-oauth/flows') && init?.method === 'POST') {
          return new Response(
            JSON.stringify({
              flow_id: 'flow_remote',
              mode: 'new_account',
              redirect_uri: 'http://127.0.0.1:1455/auth/callback',
              authorize_url: 'https://auth.openai.com/api/accounts/authorize?client_id=dynamic_agent_client',
              browser_opened: false,
              manual_required: true,
              status: 'pending',
              expires_at: '2026-12-04T19:30:00Z',
            }),
            { status: 200 },
          )
        }
        if (url.endsWith('/settings/chatgpt-oauth/flows/flow_remote/callback') && init?.method === 'POST') {
          callbackPayload = JSON.parse(String(init.body))
          const acct = {
            id: 'cgo_remote',
            label: 'Remote Account',
            issuer: 'https://auth.openai.com',
            subject: 'sub-remote',
            email: 'remote@example.com',
            client_id: 'oaiapp_remote',
            has_refresh_token: true,
            plan_usage_enabled: true,
            status: 'connected',
          }
          oauthState = { ...oauthState, accounts: [acct] }
          return new Response(
            JSON.stringify({
              flow_id: 'flow_remote',
              mode: 'new_account',
              redirect_uri: 'http://127.0.0.1:1455/auth/callback',
              browser_opened: false,
              manual_required: true,
              status: 'completed',
              account: acct,
              expires_at: '2026-12-04T19:30:00Z',
            }),
            { status: 200 },
          )
        }
        if (url.endsWith('/settings/chatgpt-oauth')) {
          return new Response(JSON.stringify(oauthState), { status: 200 })
        }
        if (url.endsWith('/settings/chatgpt-oauth/accounts/cgo_remote/models') && init?.method === 'POST') {
          return new Response(
            JSON.stringify({
              ok: true,
              account: oauthState.accounts[0],
              models: [{ id: 'gpt-5.3-codex', display_name: 'GPT-5.3 Codex' }],
              latency_ms: 64,
            }),
            { status: 200 },
          )
        }
        return new Response('{}', { status: 404 })
      }),
    )

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession, initialTab: 'system' },
      attachTo: document.body,
    })
    await flushPromises()

    expect(wrapper.text()).toContain('系统管理')
    await wrapper.get<HTMLSelectElement>('#system-locale').setValue('en')
    await flushPromises()
    expect(wrapper.text()).toContain('System')
    expect(document.documentElement.lang).toBe('en')

    const modelTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('Models'))
    await modelTabBtn!.trigger('click')
    await wrapper.get('#add-provider-btn').trigger('click')
    await wrapper.findAll('.auth-type-switch button')[1].trigger('click')

    const siwcBtn = wrapper.get<HTMLButtonElement>('[data-oai-siwc-button]')
    expect(siwcBtn.element.disabled).toBe(false)
    expect(wrapper.find('.chatgpt-oauth-banner.is-info').text()).toContain('Remote access mode')

    await siwcBtn.trigger('click')
    await flushPromises()

    const cbInput = wrapper.get<HTMLInputElement>('[data-oai-callback-input]')
    await cbInput.setValue('http://127.0.0.1:1455/auth/callback?code=c_rem&state=s_rem&client_id=oaiapp_remote')
    await wrapper.get('[data-oai-callback-submit]').trigger('click')
    await flushPromises()

    expect(callbackPayload).toEqual({
      callback_url: 'http://127.0.0.1:1455/auth/callback?code=c_rem&state=s_rem&client_id=oaiapp_remote',
    })
    expect(wrapper.text()).toContain('remote@example.com')
    expect(wrapper.text()).toContain('GPT-5.3 Codex (gpt-5.3-codex)')
    wrapper.unmount()
  })

  it('renders ChatGPT plan status, official Manage usage links, and quota error CTA cleanly', async () => {
    const control = mount(BotModelControl, {
      props: {
        options: [{ value: 'chatgpt_pro\0gpt-5.3-codex', label: 'GPT-5.3 Codex (gpt-5.3-codex)', group: 'ChatGPT Pro' }],
        modelValue: 'chatgpt_pro\0gpt-5.3-codex',
        usingChatgptPlan: true,
        chatgptAccountStatus: 'connected',
      },
    })
    await control.get('.bot-model-trigger').trigger('click')
    expect(control.find('.bot-model-plan-footer').text()).toContain('正在使用 ChatGPT 套餐')
    expect(control.get('.bot-model-plan-footer a').attributes('href')).toBe('https://chatgpt.com/settings/usage')
    control.unmount()

    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({
        since: 0,
        total: { responses: 1, reported_responses: 1, input_tokens: 100, output_tokens: 50, total_tokens: 150 },
        by_bot: [],
        by_model: [],
      }), { status: 200 })),
    )
    const usage = mount(TokenUsageView, {
      props: {
        providers: [{ id: 'p_cgo', name: 'ChatGPT Pro', auth_type: 'chatgpt_oauth', oauth_account_id: 'cgo_1', protocol: 'responses', endpoint: 'https://api.openai.com/v1/responses', models: [{ id: 'gpt-5.3-codex' }] }],
        chatgptOAuth: baseOAuthState(),
      },
    })
    await flushPromises()
    expect(usage.find('.chatgpt-usage-plan-banner').text()).toContain('不代表 ChatGPT Plus / Pro 订阅剩余配额')
    expect(usage.get('.chatgpt-usage-plan-banner a').attributes('href')).toBe('https://chatgpt.com/settings/usage')
    usage.unmount()

    const turn = mount(BotTurnBody, {
      props: {
        state: 'failed',
        message: 'ChatGPT 订阅套餐额度已达上限（subscription_sharing_usage_limit_exceeded），未自动切换至付费 API。请前往 https://chatgpt.com/settings/usage 查看用量管理，或等待额度恢复后再试。',
      },
    })
    const cta = turn.get('.bot-terminal-actions a.bot-quota-cta')
    expect(cta.attributes('href')).toBe('https://chatgpt.com/settings/usage')
    expect(cta.text()).toContain('用量管理')
    turn.unmount()
  })
})
