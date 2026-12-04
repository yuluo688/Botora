import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { reorderBots, reorderGroups } from '@/api'
import { setCsrfProvider } from '@/api/client'
import BotSidebar from '@/components/layout/BotSidebar.vue'
import { computeReorderedList } from '@/composables/useListReorder'
import type { Bot, ChatGroup, ContextMenuItem } from '@/types'

function makeBot(id: string, name: string, pinned = false): Bot {
  return {
    id,
    name,
    role: `${name}职责`,
    pinned,
    queued: 0,
    appearance: { color: 'blue', shape: 'square', style: 'volume', eyes: 'round' },
  }
}

function makeGroup(id: string, name: string, pinned = false): ChatGroup {
  return {
    id,
    name,
    topic: `${name}话题`,
    mode: 'discuss',
    max_rounds: 0,
    pinned,
    member_ids: ['b1', 'b2'],
  }
}

function dispatchPointer(
  target: EventTarget,
  type: string,
  opts: { clientX?: number; clientY?: number; pointerId?: number; pointerType?: string; button?: number },
): void {
  const PointerCtor = typeof PointerEvent !== 'undefined' ? PointerEvent : MouseEvent
  const ev = new PointerCtor(type, {
    bubbles: true,
    cancelable: true,
    clientX: opts.clientX ?? 0,
    clientY: opts.clientY ?? 0,
    button: opts.button ?? 0,
    ...(typeof PointerEvent !== 'undefined'
      ? { pointerId: opts.pointerId ?? 1, pointerType: opts.pointerType ?? 'mouse' }
      : {}),
  })
  if (typeof PointerEvent === 'undefined') {
    Object.defineProperty(ev, 'pointerId', { value: opts.pointerId ?? 1 })
    Object.defineProperty(ev, 'pointerType', { value: opts.pointerType ?? 'mouse' })
  }
  target.dispatchEvent(ev)
}

function mockRowRects(elements: Element[], rowHeight = 42, gap = 4): void {
  elements.forEach((el, index) => {
    const top = 100 + index * (rowHeight + gap)
    vi.spyOn(el, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: top,
      left: 0,
      top,
      width: 212,
      height: rowHeight,
      right: 212,
      bottom: top + rowHeight,
      toJSON: () => ({}),
    } as DOMRect)
  })
}

describe('computeReorderedList', () => {
  const items = [
    { id: 'p1', pinned: true },
    { id: 'p2', pinned: true },
    { id: 'n1', pinned: false },
    { id: 'n2', pinned: false },
  ]

  it('reorders within same section without altering pinned flags', () => {
    expect(computeReorderedList(items, 3, 2)).toEqual({
      ids: ['p1', 'p2', 'n2', 'n1'],
      pinned: undefined,
    })
    expect(computeReorderedList(items, 0, 1)).toEqual({
      ids: ['p2', 'p1', 'n1', 'n2'],
      pinned: undefined,
    })
  })

  it('pins unpinned item dragged before a pinned item and unpins pinned item dragged after unpinned items', () => {
    expect(computeReorderedList(items, 3, 1)).toEqual({
      ids: ['p1', 'n2', 'p2', 'n1'],
      pinned: { n2: true },
    })
    expect(computeReorderedList(items, 0, 2)).toEqual({
      ids: ['p2', 'n1', 'p1', 'n2'],
      pinned: { p1: false },
    })
  })

  it('returns null for invalid or no-op moves', () => {
    expect(computeReorderedList(items, 1, 1)).toBeNull()
    expect(computeReorderedList(items, -1, 1)).toBeNull()
    expect(computeReorderedList(items, 0, 4)).toBeNull()
  })
})

describe('BotSidebar drag-and-drop reordering', () => {
  afterEach(() => {
    setCsrfProvider(() => undefined)
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  function mountSidebar(opts?: {
    bots?: Bot[]
    groups?: ChatGroup[]
    search?: string
    onMenuPressStart?: (e: PointerEvent, items: ContextMenuItem[], title: string, data: Bot) => void
    onGroupMenuPressStart?: (e: PointerEvent, items: ContextMenuItem[], title: string, data: ChatGroup) => void
  }) {
    const bots = opts?.bots ?? [
      makeBot('b1', '置顶助手', true),
      makeBot('b2', '常规助手一', false),
      makeBot('b3', '常规助手二', false),
    ]
    const groups = opts?.groups ?? [
      makeGroup('g1', '产品群', false),
      makeGroup('g2', '研发群', false),
    ]
    return mount(BotSidebar, {
      attachTo: document.body,
      props: {
        bots,
        filteredBots: bots,
        activeBot: 'b1',
        groups,
        filteredGroups: groups,
        activeGroup: 'g1',
        activeMode: 'bot',
        search: opts?.search ?? '',
        globalPage: 'chat',
        canManageSettings: true,
        view: 'dashboard',
        locking: false,
        status: '已连接',
        syncError: '',
        updated: '10:00',
        getMenuItems: () => [],
        onMenuOpen: vi.fn(),
        onMenuKeyboard: vi.fn(),
        onMenuPressStart: opts?.onMenuPressStart ?? (() => {}),
        onMenuMove: () => {},
        onMenuCancel: () => {},
        onMenuClick: () => true,
        getGroupMenuItems: () => [],
        onGroupMenuOpen: () => {},
        onGroupMenuKeyboard: () => {},
        onGroupMenuPressStart: opts?.onGroupMenuPressStart ?? (() => {}),
      },
    })
  }

  it('reorders Bots via mouse drag, predicts pinned icon across boundary, and suppresses click selection', async () => {
    const wrapper = mountSidebar()
    const botRows = wrapper.findAll('section[aria-label="Bot"] .bot-row')
    mockRowRects(botRows.map((r) => r.element))

    // Drag b3 (index 2, y ~ 213) up to index 0 (y ~ 121).
    dispatchPointer(botRows[2]!.element, 'pointerdown', { clientX: 40, clientY: 213, pointerId: 7, pointerType: 'mouse' })
    dispatchPointer(window, 'pointermove', { clientX: 40, clientY: 165, pointerId: 7, pointerType: 'mouse' })
    await nextTick()
    expect(botRows[2]!.classes()).toContain('is-dragging')

    dispatchPointer(window, 'pointermove', { clientX: 40, clientY: 118, pointerId: 7, pointerType: 'mouse' })
    await nextTick()
    // Crossing into pinned zone predicts pin icon immediately on dragged row.
    expect(botRows[2]!.find('.bot-pin').exists()).toBe(true)

    dispatchPointer(window, 'pointerup', { clientX: 40, clientY: 118, pointerId: 7, pointerType: 'mouse' })
    await nextTick()

    expect(wrapper.emitted('reorder-bots')).toEqual([
      [{ ids: ['b3', 'b1', 'b2'], pinned: { b3: true } }],
    ])

    // Trailing click after drag must not switch active Bot.
    await botRows[2]!.trigger('click')
    expect(wrapper.emitted('select')).toBeUndefined()

    // Normal click without drag still selects normally.
    await botRows[1]!.trigger('click')
    expect(wrapper.emitted('select')).toEqual([['b2']])
    wrapper.unmount()
  })

  it('cancels drag on Escape without committing changes', async () => {
    const wrapper = mountSidebar()
    const botRows = wrapper.findAll('section[aria-label="Bot"] .bot-row')
    mockRowRects(botRows.map((r) => r.element))

    dispatchPointer(botRows[2]!.element, 'pointerdown', { clientX: 40, clientY: 213, pointerId: 9, pointerType: 'mouse' })
    dispatchPointer(window, 'pointermove', { clientX: 40, clientY: 165, pointerId: 9, pointerType: 'mouse' })
    await nextTick()
    expect(botRows[2]!.classes()).toContain('is-dragging')

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(botRows[2]!.classes()).not.toContain('is-dragging')
    expect(wrapper.emitted('reorder-bots')).toBeUndefined()
    wrapper.unmount()
  })

  it('supports touch drag on group handle without triggering long-press menu, and keeps body touch for scrolling/menu', async () => {
    const onGroupMenuPressStart = vi.fn()
    const wrapper = mountSidebar({ onGroupMenuPressStart })
    const groupRows = wrapper.findAll('section[aria-label="群聊"] .group-row')
    mockRowRects(groupRows.map((r) => r.element))

    // Touching row body does NOT start drag and forwards to long-press menu handler.
    dispatchPointer(groupRows[0]!.element, 'pointerdown', { clientX: 40, clientY: 121, pointerId: 11, pointerType: 'touch' })
    dispatchPointer(window, 'pointermove', { clientX: 40, clientY: 175, pointerId: 11, pointerType: 'touch' })
    await nextTick()
    expect(onGroupMenuPressStart).toHaveBeenCalledTimes(1)
    expect(groupRows[0]!.classes()).not.toContain('is-dragging')
    dispatchPointer(window, 'pointerup', { clientX: 40, clientY: 175, pointerId: 11, pointerType: 'touch' })

    // Touching .drag-handle starts drag without triggering long-press menu.
    const handle = groupRows[0]!.get('.drag-handle').element
    dispatchPointer(handle, 'pointerdown', { clientX: 190, clientY: 121, pointerId: 12, pointerType: 'touch' })
    dispatchPointer(window, 'pointermove', { clientX: 190, clientY: 175, pointerId: 12, pointerType: 'touch' })
    await nextTick()
    expect(onGroupMenuPressStart).toHaveBeenCalledTimes(1)
    expect(groupRows[0]!.classes()).toContain('is-dragging')

    dispatchPointer(window, 'pointerup', { clientX: 190, clientY: 175, pointerId: 12, pointerType: 'touch' })
    expect(wrapper.emitted('reorder-groups')).toEqual([[{ ids: ['g2', 'g1'], pinned: undefined }]])
    wrapper.unmount()
  })

  it('disables drag handles while searching and supports Alt+Arrow keyboard reordering', async () => {
    const wrapper = mountSidebar({ search: '助手' })
    expect(wrapper.findAll('.drag-handle')).toHaveLength(0)

    await wrapper.setProps({ search: '' })
    expect(wrapper.findAll('.drag-handle').length).toBeGreaterThan(0)

    const groupRows = wrapper.findAll('section[aria-label="群聊"] .group-row')
    await groupRows[1]!.trigger('keydown', { key: 'ArrowUp', altKey: true })
    expect(wrapper.emitted('reorder-groups')).toEqual([[{ ids: ['g2', 'g1'], pinned: undefined }]])
    wrapper.unmount()
  })

  it('calls PUT /api/bots/order and PUT /api/groups/order with CSRF token', async () => {
    setCsrfProvider(() => 'csrf-xyz')
    const fetchMock = vi.fn<typeof fetch>(async () => new Response(JSON.stringify([]), { status: 200 }))
    vi.stubGlobal('fetch', fetchMock)

    await reorderBots({ ids: ['b2', 'b1'] })
    await reorderGroups({ ids: ['g2', 'g1'], pinned: { g2: true } })

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/bots/order')
    expect(fetchMock.mock.calls[0]?.[1]?.method).toBe('PUT')
    expect(fetchMock.mock.calls[1]?.[0]).toBe('/api/groups/order')
    expect(fetchMock.mock.calls[1]?.[1]?.method).toBe('PUT')
  })
})
