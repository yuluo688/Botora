import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ChatPanel from '@/components/chat/ChatPanel.vue'
import SkillSettingsTab from '@/components/settings/SkillSettingsTab.vue'
import WorkspaceFiles from '@/components/workspace/WorkspaceFiles.vue'
import { setCsrfProvider } from '@/api/client'
import { formatFileSize } from '@/utils/fileTypes'
import { DEFAULT_CAPACITY_LIMITS, formatByteLimit, resolveCapacityLimits } from '@/utils/limits'
import type { Bot, SessionInfo } from '@/types'

const sampleBot: Bot = {
  id: 'b1',
  name: '容量测试助手',
  role: '文件与图片容量校验',
  queued: 0,
  pinned: false,
  appearance: { color: 'teal', shape: 'round', style: 'volume', eyes: 'round' },
}

function makeSession(overrides: Partial<SessionInfo['limits']> = {}): SessionInfo {
  return {
    csrf: 'csrf-limit-test',
    settings: true,
    password_minimum: 8,
    chat: true,
    chat_open: true,
    limits: { ...DEFAULT_CAPACITY_LIMITS, ...overrides },
  }
}

describe('capacity limits synchronization and frontend validation', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    vi.unstubAllGlobals()
  })

  it('merges backend limit overrides safely and formats IEC byte units consistently', () => {
    expect(DEFAULT_CAPACITY_LIMITS.chat_input_file_max_bytes).toBe(128 * 1024 * 1024)
    expect(DEFAULT_CAPACITY_LIMITS.chat_message_max_total_bytes).toBe(512 * 1024 * 1024)
    expect(DEFAULT_CAPACITY_LIMITS.chat_input_file_max_count).toBe(20)
    expect(DEFAULT_CAPACITY_LIMITS.chat_input_image_max_bytes).toBe(16 * 1024 * 1024)
    expect(DEFAULT_CAPACITY_LIMITS.chat_input_image_max_count).toBe(10)
    expect(DEFAULT_CAPACITY_LIMITS.workspace_file_max_bytes).toBe(2 * 1024 * 1024 * 1024)
    expect(DEFAULT_CAPACITY_LIMITS.image_resample_max_dimension).toBe(4096)

    const resolved = resolveCapacityLimits({
      chat_input_file_max_bytes: 64 * 1024 * 1024,
      workspace_file_max_bytes: 0, // non-positive ignored in favor of default
      chat_input_file_max_count: 5,
    })
    expect(resolved.chat_input_file_max_bytes).toBe(64 * 1024 * 1024)
    expect(resolved.workspace_file_max_bytes).toBe(DEFAULT_CAPACITY_LIMITS.workspace_file_max_bytes)
    expect(resolved.chat_input_file_max_count).toBe(5)

    expect(formatByteLimit(128 * 1024)).toBe('128 KiB')
    expect(formatByteLimit(256 * 1024 * 1024)).toBe('256 MiB')
    expect(formatByteLimit(2 * 1024 * 1024 * 1024)).toBe('2 GiB')

    expect(formatFileSize(0)).toBe('0 B')
    expect(formatFileSize(1536)).toBe('1.5 KiB')
    expect(formatFileSize(5 * 1024 * 1024)).toBe('5.0 MiB')
    expect(formatFileSize(2 * 1024 * 1024 * 1024)).toBe('2 GiB')
  })

  it('rejects oversized chat files and excess message total using live backend session limits', async () => {
    setCsrfProvider(() => 'csrf-limit-test')
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ id: 'f1', name: 'ok.txt', mime_type: 'text/plain', size: 120 }), { status: 201 }),
    )
    vi.stubGlobal('fetch', fetchMock)

    const session = makeSession({
      chat_input_file_max_bytes: 150,
      chat_message_max_total_bytes: 200,
      chat_input_file_max_count: 3,
    })
    const wrapper = mount(ChatPanel, {
      props: {
        bot: sampleBot,
        bots: [sampleBot],
        draft: '',
        session,
        taskState: () => '已完成',
        conversation: { id: 'b1', turns: [] },
      },
      global: { stubs: { Teleport: true } },
    })

    // Oversize single file (> 150 B) is rejected locally without calling upload API.
    const bigFile = new File(['x'.repeat(151)], 'too-large.bin', { type: 'application/octet-stream' })
    await wrapper.find('section').trigger('drop', {
      dataTransfer: { files: [bigFile], types: ['Files'] },
    })
    await flushPromises()
    expect(fetchMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('150 B')

    // First 120 B file uploads cleanly.
    const okFile = new File(['x'.repeat(120)], 'first.txt', { type: 'text/plain' })
    await wrapper.find('section').trigger('drop', {
      dataTransfer: { files: [okFile], types: ['Files'] },
    })
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(1)

    // Second 100 B file stays under 150 B per-file limit, but 120 + 100 = 220 B > 200 B message total.
    const overTotalFile = new File(['y'.repeat(100)], 'second.txt', { type: 'text/plain' })
    await wrapper.find('section').trigger('drop', {
      dataTransfer: { files: [overTotalFile], types: ['Files'] },
    })
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('200 B')

    wrapper.unmount()
  })

  it('displays dynamic WorkspaceFiles capacity hints from backend limits', async () => {
    setCsrfProvider(() => 'csrf-limit-test')
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(new Response(JSON.stringify([]), { status: 200 })),
    )

    const wrapper = mount(WorkspaceFiles, {
      props: {
        bot: sampleBot,
        active: true,
        drafts: {},
        session: makeSession({ workspace_file_max_bytes: 2 * 1024 * 1024 * 1024 }),
      },
    })
    await flushPromises()
    expect(wrapper.text()).toContain('2 GiB')

    await wrapper.setProps({
      session: makeSession({ workspace_file_max_bytes: 512 * 1024 * 1024 }),
    })
    await flushPromises()
    expect(wrapper.text()).toContain('512 MiB')
    wrapper.unmount()
  })

  it('enforces backend skill_max_bytes in SkillSettingsTab', async () => {
    setCsrfProvider(() => 'csrf-limit-test')
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify([]), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(SkillSettingsTab, {
      props: {
        limits: { ...DEFAULT_CAPACITY_LIMITS, skill_max_bytes: 64 },
      },
      global: { stubs: { Teleport: true } },
    })
    await flushPromises()

    const addBtn = wrapper.findAll('button').find((b) => b.text().includes('新建 Skill') || b.text().includes('创建'))
    expect(addBtn).toBeDefined()
    await addBtn!.trigger('click')
    const textInputs = wrapper
      .findAll('input')
      .filter((el) => !el.attributes('type') || el.attributes('type') === 'text')
    expect(textInputs.length).toBeGreaterThanOrEqual(3)
    await textInputs[0]!.setValue('oversize-skill')
    await textInputs[1]!.setValue('超长技能')
    await textInputs[2]!.setValue('用于验证 Skill 正文长度限制')
    const contentInput = wrapper.get('textarea')
    await contentInput.setValue('k'.repeat(80))
    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存'))
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('64 B')
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST' || init?.method === 'PUT')).toBe(false)
    wrapper.unmount()
  })
})
