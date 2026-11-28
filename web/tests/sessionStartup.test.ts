import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import App from '@/App.vue'
import { setCsrfProvider } from '@/api/client'
import AuthScreen from '@/components/auth/AuthScreen.vue'
import type { SessionInfo } from '@/types'

const session: SessionInfo = {
  csrf: 'synthetic-token',
  settings: false,
  password_minimum: 8,
  chat: true,
  chat_open: true,
  x_account_id: '',
  github_login: false,
  workspace_patches: false,
  desktop_editor: false,
  browser_login_url: '',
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
      },
    ]])
  })
})
