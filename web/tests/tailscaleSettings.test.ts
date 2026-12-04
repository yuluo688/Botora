import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ApplicationSettings from '@/components/settings/ApplicationSettings.vue'
import { setCsrfProvider } from '@/api/client'
import type { AppSettings, SessionInfo, TailscaleStatus } from '@/types'

const sampleSession: SessionInfo = {
  csrf: 'token-123',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

function makeStatus(overrides: Partial<TailscaleStatus> = {}): TailscaleStatus {
  return {
    mode: 'off',
    active: false,
    state: 'disabled',
    summary: '当前未启用 Tailscale 接入。',
    local_url: 'http://127.0.0.1:8787',
    client_installed: true,
    client_state: 'Running',
    client_dns_name: 'mac-mini.tail9.ts.net',
    client_ips: ['100.64.1.2'],
    client_https_ready: true,
    client_serve_cmd: 'tailscale serve --bg http://127.0.0.1:8787',
    tsnet_cert_ready: false,
    ...overrides,
  }
}

describe('Tailscale remote access settings tab', () => {
  afterEach(() => {
    vi.useRealTimers()
    setCsrfProvider(() => undefined)
    vi.unstubAllGlobals()
  })

  it('switches modes, validates, saves client mode, and reports dirty state', async () => {
    let savedSettings: AppSettings = {
      revision: 1,
      tailscale: { mode: 'off' },
    }
    let liveStatus = makeStatus()

    const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
      if (input.endsWith('/settings/tailscale')) {
        return new Response(JSON.stringify(liveStatus), { status: 200 })
      }
      if (input.endsWith('/settings') && init?.method === 'PUT') {
        const next = JSON.parse(init.body as string) as AppSettings
        savedSettings = {
          ...next,
          revision: savedSettings.revision + 1,
        }
        liveStatus = makeStatus({
          mode: 'client',
          active: true,
          state: 'running',
          summary: '已通过本机 Tailscale 接入',
          access_urls: ['https://mac-mini.tail9.ts.net', 'http://100.64.1.2:8787'],
        })
        return new Response(JSON.stringify({
          settings: savedSettings,
          session: sampleSession,
          https: false,
          linux: false,
        }), { status: 200 })
      }
      return new Response(JSON.stringify({
        settings: savedSettings,
        session: sampleSession,
        https: false,
        linux: false,
      }), { status: 200 })
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession, initialTab: 'remote' },
    })
    await flushPromises()

    expect(wrapper.find('[aria-label="远程访问"]').text()).toContain('连接状态')
    const localOnly = wrapper.get<HTMLInputElement>('#remote-local-only')
    const requireHTTPS = wrapper.get<HTMLInputElement>('#remote-require-https')
    expect(localOnly.element.checked).toBe(false)
    expect(requireHTTPS.element.checked).toBe(false)
    expect(requireHTTPS.element.disabled).toBe(false)
    await localOnly.setValue(true)
    expect(requireHTTPS.element.disabled).toBe(true)

    await localOnly.setValue(false)
    await wrapper.get('#remote-listen').setValue('192.168.1.20:8796')
    await wrapper.get('#remote-origins').setValue('http://botora.home:8796\nhttp://203.0.113.42:18796')
    await requireHTTPS.setValue(true)
    expect(wrapper.get<HTMLInputElement>('#remote-listen').element.disabled).toBe(true)
    await requireHTTPS.setValue(false)

    await wrapper.get<HTMLInputElement>('input[type="radio"][value="tsnet"]').setValue(true)
    expect(wrapper.get<HTMLInputElement>('#tailscale-tsnet-https').element.checked).toBe(false)

    const clientRadio = wrapper.get<HTMLInputElement>('input[type="radio"][value="client"]')
    await clientRadio.setValue(true)
    await flushPromises()

    // Disabling both client_direct and client_serve shows validation error without PUT.
    const directSwitch = wrapper.get<HTMLInputElement>('#tailscale-client-direct')
    await directSwitch.setValue(false)
    await wrapper.get('#save-tailscale-btn').trigger('click')
    await flushPromises()
    expect(wrapper.get('[aria-label="远程访问"] [role="alert"]').text()).toContain('至少需要开启')

    // Enable both direct + serve and save.
    await directSwitch.setValue(true)
    const serveSwitch = wrapper.get<HTMLInputElement>('#tailscale-client-serve')
    await serveSwitch.setValue(true)
    await wrapper.get('#save-tailscale-btn').trigger('click')
    await flushPromises()

    expect(savedSettings.remote_access).toEqual({
      local_only: false,
      require_https: false,
      listen: '192.168.1.20:8796',
      origins: ['http://botora.home:8796', 'http://203.0.113.42:18796'],
    })
    expect(savedSettings.tailscale).toMatchObject({
      mode: 'client',
      client_direct: true,
      client_serve: true,
      serve_port: 443,
    })
    expect(wrapper.get('[aria-label="远程访问"]').text()).toContain('https://mac-mini.tail9.ts.net')
    wrapper.unmount()
  })

  it('handles tsnet auth_key preservation/clearing, needs_login link polling, and logout', async () => {
    vi.useFakeTimers()
    let savedSettings: AppSettings = {
      revision: 0,
      tailscale: {
        mode: 'tsnet',
        hostname: 'my-botora',
        has_auth_key: true,
        tsnet_http: true,
        tsnet_https: true,
      },
    }
    let pollCount = 0

    const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
      if (input.endsWith('/settings/tailscale/logout') && init?.method === 'POST') {
        const res = makeStatus({
          mode: 'tsnet',
          state: 'needs_login',
          summary: '节点等待 Tailscale 登录授权',
          tsnet_state: 'NeedsLogin',
          auth_url: 'https://login.tailscale.com/a/new-login',
        })
        return new Response(JSON.stringify(res), { status: 200 })
      }
      if (input.endsWith('/settings/tailscale')) {
        pollCount += 1
        if (pollCount === 1) {
          return new Response(JSON.stringify(makeStatus({
            mode: 'tsnet',
            state: 'needs_login',
            summary: '等待登录',
            tsnet_state: 'NeedsLogin',
            auth_url: 'https://login.tailscale.com/a/initial',
          })), { status: 200 })
        }
        return new Response(JSON.stringify(makeStatus({
          mode: 'tsnet',
          active: true,
          state: 'running',
          summary: '内置 Tailscale 节点已在线',
          tsnet_state: 'Running',
          tsnet_dns_name: 'my-botora.tail9.ts.net',
          tsnet_ips: ['100.64.9.9'],
          tsnet_cert_ready: true,
          access_urls: ['https://my-botora.tail9.ts.net', 'http://my-botora.tail9.ts.net'],
        })), { status: 200 })
      }
      if (input.endsWith('/settings') && init?.method === 'PUT') {
        const next = JSON.parse(init.body as string) as AppSettings
        savedSettings = {
          ...next,
          revision: savedSettings.revision + 1,
          tailscale: {
            ...next.tailscale!,
            has_auth_key: next.tailscale?.clear_auth_key ? false : Boolean(next.tailscale?.auth_key || savedSettings.tailscale?.has_auth_key),
            auth_key: '',
            clear_auth_key: false,
          },
        }
      }
      return new Response(JSON.stringify({
        settings: savedSettings,
        session: sampleSession,
        https: false,
        linux: false,
      }), { status: 200 })
    })
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession, initialTab: 'remote', page: true },
    })
    await flushPromises()

    expect(wrapper.get('a[href="https://login.tailscale.com/a/initial"]').text()).toContain('打开授权链接')

    // Polling after 3.5s transitions status to running automatically.
    await vi.advanceTimersByTimeAsync(3600)
    await flushPromises()
    expect(wrapper.get('[aria-label="远程访问"]').text()).toContain('https://my-botora.tail9.ts.net')

    // Clearing stored AuthKey sends clear_auth_key=true on save.
    await wrapper.get('.tailscale-clear-key-btn').trigger('click')
    await wrapper.get('#save-tailscale-btn').trigger('click')
    await flushPromises()
    expect(savedSettings.tailscale?.has_auth_key).toBe(false)

    // Logout button opens ConfirmDialog and calls /settings/tailscale/logout.
    await wrapper.get('#tailscale-tsnet-logout').trigger('click')
    await flushPromises()
    const confirmBtn = document.body.querySelector('dialog.confirm-dialog .danger-button') as HTMLButtonElement | null
    expect(confirmBtn).not.toBeNull()
    confirmBtn!.click()
    await flushPromises()
    expect(wrapper.find('a[href="https://login.tailscale.com/a/new-login"]').exists()).toBe(true)

    wrapper.unmount()
  })
})
