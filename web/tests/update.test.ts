import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ApplicationSettings from '@/components/settings/ApplicationSettings.vue'
import SystemUpdateTab from '@/components/settings/SystemUpdateTab.vue'
import { setCsrfProvider } from '@/api/client'
import type { AppSettings, SessionInfo, SystemUpdateStatus } from '@/types'

const sampleSession: SessionInfo = {
  csrf: 'token-update',
  settings: true,
  password_minimum: 8,
  chat: true,
  chat_open: true,
}

const sampleStatus: SystemUpdateStatus = {
  current_version: '1.0.0',
  commit: 'abc1234',
  schema_version: 1,
  install_kind: 'windows-installer',
  can_self_update: true,
  can_self_restart: true,
  preferences: {
    auto_check: true,
    auto_download: true,
    channel: 'stable',
    mirror_url: '',
  },
  state: 'idle',
  progress: 0,
  update_available: false,
  schema_compatible: true,
  signature_verified: true,
  ready_to_install: false,
  blockers: {
    active_tasks: 0,
    queued_tasks: 0,
    manual_takeovers: 0,
    wait_idle_pending: false,
  },
}

describe('SystemUpdateTab in ApplicationSettings', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    vi.unstubAllGlobals()
  })

  it('offers the macOS release page for an app bundle update', async () => {
    const releaseUrl = 'https://github.com/yuluo688/Botora/releases/tag/v1.1.0'
    const status: SystemUpdateStatus = {
      ...sampleStatus,
      install_kind: 'macos-app',
      can_self_update: false,
      can_self_restart: false,
      env_reason: '用新版 DMG 替换应用',
      state: 'available',
      update_available: true,
      latest: {
        version: '1.1.0',
        channel: 'stable',
        published_at: '2026-11-28T10:00:00Z',
        schema_version: 1,
        release_url: releaseUrl,
      },
    }
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(status))))
    const wrapper = mount(SystemUpdateTab, { props: { savedSettings: { revision: 1 } } })
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('macOS 应用版')
      expect(wrapper.text()).toContain(status.env_reason)
      expect(wrapper.get(`a[href="${releaseUrl}"]`).text()).toContain('下载 macOS 安装包')
      expect(wrapper.find('#update-auto-download').exists()).toBe(false)
      expect(wrapper.text()).not.toContain('备份并更新重启')
    } finally {
      wrapper.unmount()
    }
  })

  it('checks, downloads, warns on blockers, and applies updates while keeping preferences editable', async () => {
    setCsrfProvider(() => 'token-update')
    let currentSettings: AppSettings = {
      revision: 2,
      update_auto_check: true,
      update_auto_download: true,
      update_channel: 'stable',
      update_mirror_url: '',
    }
    let currentStatus: SystemUpdateStatus = { ...sampleStatus }

    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.endsWith('/settings') && (!init?.method || init.method === 'GET')) {
          return new Response(
            JSON.stringify({ settings: currentSettings, session: sampleSession, https: false, linux: false }),
            { status: 200 },
          )
        }
        if (url.endsWith('/settings') && init?.method === 'PUT') {
          const body = JSON.parse(String(init.body)) as AppSettings
          currentSettings = { ...body, revision: currentSettings.revision + 1 }
          return new Response(
            JSON.stringify({ settings: currentSettings, session: sampleSession, https: false, linux: false }),
            { status: 200 },
          )
        }
        if (url.endsWith('/system/update') && (!init?.method || init.method === 'GET')) {
          return new Response(JSON.stringify(currentStatus), { status: 200 })
        }
        if (url.endsWith('/system/update/check') && init?.method === 'POST') {
          currentStatus = {
            ...currentStatus,
            state: 'available',
            update_available: true,
            latest: {
              version: '1.1.0',
              channel: 'stable',
              published_at: '2026-11-28T10:00:00Z',
              schema_version: 30,
              release_notes: '新增自动更新测试说明',
            },
            asset: {
              name: 'botora-setup-windows-amd64.exe',
              url: 'https://example.org/botora-setup.exe',
              size: 1024 * 1024 * 12,
              sha256: 'a'.repeat(64),
              kind: 'installer',
            },
          }
          return new Response(JSON.stringify(currentStatus), { status: 200 })
        }
        if (url.endsWith('/system/update/download') && init?.method === 'POST') {
          currentStatus = {
            ...currentStatus,
            state: 'ready',
            progress: 100,
            ready_to_install: true,
            staged_version: '1.1.0',
            blockers: {
              active_tasks: 1,
              queued_tasks: 0,
              manual_takeovers: 0,
              wait_idle_pending: false,
            },
          }
          return new Response(JSON.stringify(currentStatus), { status: 200 })
        }
        if (url.endsWith('/system/update/apply') && init?.method === 'POST') {
          const req = JSON.parse(String(init.body)) as { wait_idle?: boolean; force?: boolean }
          if (req.wait_idle) {
            currentStatus = {
              ...currentStatus,
              state: 'waiting_idle',
              wait_idle_pending: true,
            }
            return new Response(JSON.stringify(currentStatus), { status: 200 })
          }
          return new Response(JSON.stringify({ ...currentStatus, state: 'applying' }), { status: 202 })
        }
        return new Response('{}', { status: 200 })
      }),
    )

    const wrapper = mount(ApplicationSettings, {
      props: { session: sampleSession },
      attachTo: document.body,
    })
    await flushPromises()

    const updateTabBtn = wrapper.findAll('.app-settings-nav button').find((b) => b.text().includes('系统更新'))
    expect(updateTabBtn).toBeDefined()
    await updateTabBtn!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('1.0.0')
    expect(wrapper.text()).toContain('Windows 安装版')

    await wrapper.get('#check-update-btn').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('发现新版本 v1.1.0')
    expect(wrapper.text()).toContain('新增自动更新测试说明')

    const downloadBtn = wrapper.findAll('button').find((b) => b.text().includes('下载更新包'))
    await downloadBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('1 个执行中任务')

    const waitIdleBtn = wrapper.findAll('button').find((b) => b.text().includes('等待空闲后自动更新'))
    await waitIdleBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('取消空闲等待')

    await wrapper.find('#update-mirror').setValue('https://mirror.example.org')
    expect(wrapper.find('.settings-dirty-badge').exists()).toBe(true)
    const savePrefsBtn = wrapper.findAll('button').find((b) => b.text().includes('保存策略'))
    await savePrefsBtn!.trigger('click')
    await flushPromises()
    expect(currentSettings.update_mirror_url).toBe('https://mirror.example.org')

    wrapper.unmount()
  })
})
