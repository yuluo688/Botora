import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import AppearanceEditor from '@/components/bot/AppearanceEditor.vue'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import { setCsrfProvider } from '@/api/client'
import { BOT_COLORS, BOT_EFFECTS, BOT_EYES, BOT_SHAPES } from '@/constants/appearance'
import { resetThemeForTest, setThemePreference } from '@/composables/useTheme'
import { creatureSVG, normalizeAppearance, randomAppearance, resolveEyes } from '@/utils/avatarSvg'

describe('bot appearance helpers', () => {
  afterEach(() => {
    window.localStorage.clear()
    delete document.documentElement.dataset.theme
    resetThemeForTest()
  })

  it('normalizes invalid or missing appearance properties to safe defaults', () => {
    expect(normalizeAppearance(null)).toEqual({
      color: 'blue',
      shape: 'square',
      style: 'volume',
      eyes: 'round',
      followState: true,
    })

    expect(
      normalizeAppearance({
        color: 'neon' as never,
        shape: 'octagon' as never,
        style: 'flat',
        eyes: 'wink',
        followState: false,
      }),
    ).toEqual({
      color: 'blue',
      shape: 'square',
      style: 'flat',
      eyes: 'wink',
      followState: false,
    })

    expect(
      normalizeAppearance({
        color: 'lavender',
        shape: 'cat',
        style: 'volume',
        eyes: 'curious',
        followState: true,
      }),
    ).toEqual({
      color: 'lavender',
      shape: 'cat',
      style: 'volume',
      eyes: 'curious',
      followState: true,
    })

    for (const removed of ['natural', 'bean', 'slim', 'dot', 'happy', 'sparkle', 'calm']) {
      expect(normalizeAppearance({ eyes: removed as never }).eyes).toBe('round')
    }
  })

  it('resolves expressions based on state and followState preference', () => {
    expect(resolveEyes('round', 'working', true)).toBe('focused')
    expect(resolveEyes('round', 'waiting', true)).toBe('curious')
    expect(resolveEyes('round', 'paused', true)).toBe('sleepy')
    expect(resolveEyes('wink', 'working', true)).toBe('wink')
    expect(resolveEyes('wink', 'success', true)).toBe('wink')
    expect(resolveEyes('focused', 'success', true)).toBe('wink')
    expect(resolveEyes('wink', 'error', true)).toBe('concerned')
    expect(resolveEyes('wink', 'success', false)).toBe('wink')
  })

  it('generates V2 3D clay and flat SVG markup across 18 colors, 12 shapes, and 9 visible-eye presets', () => {
    expect(BOT_COLORS).toHaveLength(18)
    expect(BOT_SHAPES).toHaveLength(12)
    expect(BOT_EYES).toHaveLength(9)

    const volumeSvg = creatureSVG(
      { color: 'purple', shape: 'cat', style: 'volume', eyes: 'round' },
      { state: 'working', uniqueId: 'avatar-42' },
    )
    expect(volumeSvg).toContain('<radialGradient id="avatar-42"')
    expect(volumeSvg).toContain('<linearGradient id="avatar-42-sd"')
    expect(volumeSvg).toContain('clipPath id="avatar-42-clip"')
    expect(volumeSvg).toContain('stroke="url(#avatar-42-sd)"')
    expect(volumeSvg).toContain('data-part="gaze"')
    expect(volumeSvg).toContain('data-effect="volume"')

    const brightFlatSvg = creatureSVG(
      { color: 'yellow', shape: 'capsule', style: 'flat', eyes: 'focused' },
      { state: 'idle', uniqueId: 'avatar-flat' },
    )
    expect(brightFlatSvg).not.toContain('<radialGradient')
    expect(brightFlatSvg).toContain('#13222E')

    const lightVolumeBlue = creatureSVG(
      { color: 'blue', shape: 'square', style: 'volume', eyes: 'round' },
      { state: 'idle', uniqueId: 'avatar-light-blue', theme: 'light' },
    )
    expect(lightVolumeBlue).toContain('stop-opacity=".96"')
    expect(lightVolumeBlue).toContain('fill="#FFFFFF"')

    const lightVolumeYellow = creatureSVG(
      { color: 'yellow', shape: 'round', style: 'volume', eyes: 'round' },
      { state: 'idle', uniqueId: 'avatar-light-yellow', theme: 'light' },
    )
    expect(lightVolumeYellow).toContain('fill="#13222E"')
  })

  it('re-renders BotAvatar SVG reactively when theme changes', async () => {
    setThemePreference('dark')
    const wrapper = mount(BotAvatar, {
      props: {
        id: 'b1',
        appearance: { color: 'blue', shape: 'square', style: 'volume', eyes: 'round', followState: true },
      },
    })
    expect(wrapper.html()).toContain('#F2F3EE')

    setThemePreference('light')
    await flushPromises()
    expect(wrapper.html()).toContain('fill="#FFFFFF"')
    expect(wrapper.html()).toContain('stop-opacity=".96"')
    wrapper.unmount()
  })

  it('tracks pointer only while hovering the bot avatar or its row card and ignores static avatars', async () => {
    const rafSpy = vi
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb: FrameRequestCallback) => {
        cb(0)
        return 1
      })
    const cancelSpy = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {})

    const row = document.createElement('button')
    row.className = 'bot-row'
    document.body.appendChild(row)

    try {
      const standalone = mount(BotAvatar, {
        props: { id: 'b0', state: 'idle' },
      })
      const rowBot = mount(BotAvatar, {
        attachTo: row,
        props: { id: 'b1', state: 'idle' },
      })
      const fixed = mount(BotAvatar, {
        props: { id: 'b2', state: 'idle', static: true },
      })

      vi.spyOn(standalone.element, 'getBoundingClientRect').mockReturnValue({
        left: 320,
        top: 16,
        right: 348,
        bottom: 44,
        width: 28,
        height: 28,
        x: 320,
        y: 16,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(row, 'getBoundingClientRect').mockReturnValue({
        left: 16,
        top: 110,
        right: 244,
        bottom: 164,
        width: 228,
        height: 54,
        x: 16,
        y: 110,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(rowBot.element, 'getBoundingClientRect').mockReturnValue({
        left: 26,
        top: 121,
        right: 58,
        bottom: 153,
        width: 32,
        height: 32,
        x: 26,
        y: 121,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(fixed.element, 'getBoundingClientRect').mockReturnValue({
        left: 60,
        top: 180,
        right: 92,
        bottom: 212,
        width: 32,
        height: 32,
        x: 60,
        y: 180,
        toJSON: () => ({}),
      } as DOMRect)

      const moveTo = async (clientX: number, clientY: number, pointerType = 'mouse') => {
        const ev = new Event('pointermove') as PointerEvent
        Object.defineProperty(ev, 'clientX', { value: clientX })
        Object.defineProperty(ev, 'clientY', { value: clientY })
        Object.defineProperty(ev, 'pointerType', { value: pointerType })
        window.dispatchEvent(ev)
        await flushPromises()
      }

      // Hovering inside the sidebar bot row activates ONLY that row's bot
      await moveTo(120, 140)
      expect(rowBot.attributes('data-gaze-active')).toBe('true')
      expect(standalone.attributes('data-gaze-active')).toBeUndefined()
      const rowLookX = Number((rowBot.element as HTMLElement).style.getPropertyValue('--look-x'))
      const rowTilt = Number((rowBot.element as HTMLElement).style.getPropertyValue('--look-tilt'))
      expect(rowLookX).toBeGreaterThan(6)
      expect(rowTilt).toBeGreaterThan(10)

      // Moving cursor over the chat panel leaves ALL bots neutral
      await moveTo(476, 136)
      expect(rowBot.attributes('data-gaze-active')).toBeUndefined()
      expect(standalone.attributes('data-gaze-active')).toBeUndefined()
      expect((rowBot.element as HTMLElement).style.getPropertyValue('--look-x')).toBe('0')

      // Hovering directly over the standalone header avatar tracks inside it with expressive amplitude
      await moveTo(345, 30)
      expect(standalone.attributes('data-gaze-active')).toBe('true')
      expect(rowBot.attributes('data-gaze-active')).toBeUndefined()
      expect(Number((standalone.element as HTMLElement).style.getPropertyValue('--look-x'))).toBeGreaterThan(6)

      // Touch events clear hover gaze instead of sticking
      await moveTo(345, 30, 'touch')
      expect(standalone.attributes('data-gaze-active')).toBeUndefined()

      // Hovering directly over a static avatar remains neutral
      await moveTo(76, 196)
      expect(fixed.attributes('data-gaze-active')).toBeUndefined()

      standalone.unmount()
      rowBot.unmount()
      fixed.unmount()
    } finally {
      row.remove()
      rafSpy.mockRestore()
      cancelSpy.mockRestore()
    }
  })

  it('tracks pointer across the entire bot sidebar without row-gap or margin dead zones', async () => {
    const rafSpy = vi
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb: FrameRequestCallback) => {
        cb(0)
        return 1
      })
    const cancelSpy = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {})

    const sidebar = document.createElement('aside')
    sidebar.className = 'bot-sidebar'
    const row1 = document.createElement('button')
    row1.className = 'bot-row'
    const row2 = document.createElement('button')
    row2.className = 'bot-row'
    sidebar.append(row1, row2)
    document.body.appendChild(sidebar)

    try {
      const bot1 = mount(BotAvatar, {
        attachTo: row1,
        props: { id: 'b1', state: 'idle' },
      })
      const bot2 = mount(BotAvatar, {
        attachTo: row2,
        props: { id: 'b2', state: 'idle' },
      })

      vi.spyOn(sidebar, 'getBoundingClientRect').mockReturnValue({
        left: 0,
        top: 0,
        right: 244,
        bottom: 800,
        width: 244,
        height: 800,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(bot1.element, 'getBoundingClientRect').mockReturnValue({
        left: 24,
        top: 180,
        right: 54,
        bottom: 210,
        width: 30,
        height: 30,
        x: 24,
        y: 180,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(bot2.element, 'getBoundingClientRect').mockReturnValue({
        left: 24,
        top: 226,
        right: 54,
        bottom: 256,
        width: 30,
        height: 30,
        x: 24,
        y: 226,
        toJSON: () => ({}),
      } as DOMRect)

      const moveTo = async (clientX: number, clientY: number) => {
        const ev = new Event('pointermove') as PointerEvent
        Object.defineProperty(ev, 'clientX', { value: clientX })
        Object.defineProperty(ev, 'clientY', { value: clientY })
        Object.defineProperty(ev, 'pointerType', { value: 'mouse' })
        window.dispatchEvent(ev)
        await flushPromises()
      }

      // Hovering in the gap between rows keeps both bots smoothly tracking toward the cursor
      await moveTo(120, 218)
      expect(bot1.attributes('data-gaze-active')).toBe('true')
      expect(bot2.attributes('data-gaze-active')).toBe('true')
      expect(Number((bot1.element as HTMLElement).style.getPropertyValue('--look-y'))).toBeGreaterThan(2)
      expect(Number((bot2.element as HTMLElement).style.getPropertyValue('--look-y'))).toBeLessThan(-2)

      // Hovering in the left margin to the left of the avatars looks left
      await moveTo(8, 195)
      expect(bot1.attributes('data-gaze-active')).toBe('true')
      expect(Number((bot1.element as HTMLElement).style.getPropertyValue('--look-x'))).toBeLessThan(-4)

      // Hovering in empty space below the list looks down
      await moveTo(40, 400)
      expect(bot2.attributes('data-gaze-active')).toBe('true')
      expect(Number((bot2.element as HTMLElement).style.getPropertyValue('--look-y'))).toBeGreaterThan(5)

      // Moving out into the chat panel resets sidebar bots to neutral
      await moveTo(480, 200)
      expect(bot1.attributes('data-gaze-active')).toBeUndefined()
      expect(bot2.attributes('data-gaze-active')).toBeUndefined()

      bot1.unmount()
      bot2.unmount()
    } finally {
      sidebar.remove()
      rafSpy.mockRestore()
      cancelSpy.mockRestore()
    }
  })

  it('tracks pointer across the bot edit dialog for the large preview avatar while keeping thumbnails static', async () => {
    const rafSpy = vi
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb: FrameRequestCallback) => {
        cb(0)
        return 1
      })
    const cancelSpy = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {})

    const dialog = document.createElement('dialog')
    dialog.className = 'bot-dialog bot-form-dialog'
    dialog.setAttribute('open', '')
    const editor = document.createElement('div')
    editor.className = 'appearance-editor'
    dialog.appendChild(editor)
    document.body.appendChild(dialog)

    try {
      const previewBot = mount(BotAvatar, {
        attachTo: editor,
        props: { id: 'preview', state: 'idle' },
      })
      const thumbBot = mount(BotAvatar, {
        attachTo: editor,
        props: { id: 'thumb', state: 'idle', static: true },
      })

      vi.spyOn(dialog, 'getBoundingClientRect').mockReturnValue({
        left: 100,
        top: 60,
        right: 1000,
        bottom: 760,
        width: 900,
        height: 700,
        x: 100,
        y: 60,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(editor, 'getBoundingClientRect').mockReturnValue({
        left: 124,
        top: 190,
        right: 976,
        bottom: 690,
        width: 852,
        height: 500,
        x: 124,
        y: 190,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(previewBot.element, 'getBoundingClientRect').mockReturnValue({
        left: 180,
        top: 230,
        right: 324,
        bottom: 374,
        width: 144,
        height: 144,
        x: 180,
        y: 230,
        toJSON: () => ({}),
      } as DOMRect)
      vi.spyOn(thumbBot.element, 'getBoundingClientRect').mockReturnValue({
        left: 520,
        top: 420,
        right: 568,
        bottom: 468,
        width: 48,
        height: 48,
        x: 520,
        y: 420,
        toJSON: () => ({}),
      } as DOMRect)

      const moveTo = async (clientX: number, clientY: number) => {
        const ev = new Event('pointermove') as PointerEvent
        Object.defineProperty(ev, 'clientX', { value: clientX })
        Object.defineProperty(ev, 'clientY', { value: clientY })
        Object.defineProperty(ev, 'pointerType', { value: 'mouse' })
        window.dispatchEvent(ev)
        await flushPromises()
      }

      // Hovering over the dialog choices area (outside the 144px avatar box) tracks smoothly
      await moveTo(350, 302)
      expect(previewBot.attributes('data-gaze-active')).toBe('true')
      expect(thumbBot.attributes('data-gaze-active')).toBeUndefined()
      const nearLookX = Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-x'))
      expect(nearLookX).toBeGreaterThan(2)
      expect(nearLookX).toBeLessThan(6)

      // Moving directly to avatar center looks straight ahead without NaN
      await moveTo(252, 302)
      expect(Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-x'))).toBe(0)
      expect(Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-y'))).toBe(0)

      // Moving further into the right side of the dialog increases gaze amplitude proportionally
      await moveTo(650, 520)
      const farLookX = Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-x'))
      const farLookY = Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-y'))
      expect(farLookX).toBeGreaterThan(nearLookX)
      expect(farLookY).toBeGreaterThan(3.5)

      // Moving onto the dimmed backdrop outside the open modal tracks radially without corner-pinning
      await moveTo(40, 40)
      expect(previewBot.attributes('data-gaze-active')).toBe('true')
      const upLeftX = Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-x'))
      const upLeftY = Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-y'))
      expect(upLeftX).toBeLessThan(-3)
      expect(upLeftY).toBeLessThan(-5)

      await moveTo(20, 302)
      expect(Number((previewBot.element as HTMLElement).style.getPropertyValue('--look-x'))).toBeLessThan(-6)

      // Toggling active state while pointer remains inside updates gaze immediately
      await previewBot.setProps({ static: true })
      await flushPromises()
      expect(previewBot.attributes('data-gaze-active')).toBeUndefined()
      await previewBot.setProps({ static: false })
      await flushPromises()
      expect(previewBot.attributes('data-gaze-active')).toBe('true')

      // Leaving the window / losing focus resets the preview avatar to neutral
      window.dispatchEvent(new Event('blur'))
      await flushPromises()
      expect(previewBot.attributes('data-gaze-active')).toBeUndefined()
      expect((previewBot.element as HTMLElement).style.getPropertyValue('--look-x')).toBe('0')

      previewBot.unmount()
      thumbBot.unmount()
    } finally {
      dialog.remove()
      rafSpy.mockRestore()
      cancelSpy.mockRestore()
    }
  })

  it('randomAppearance picks valid appearance presets and varies across calls', () => {
    const colorIds = new Set(BOT_COLORS.map((c) => c.id))
    const shapeIds = new Set(BOT_SHAPES.map((s) => s.id))
    const effectIds = new Set(BOT_EFFECTS.map((e) => e.id))
    const eyeIds = new Set(BOT_EYES.map((e) => e.id))

    const seen = new Set<string>()
    for (let i = 0; i < 24; i++) {
      const picked = randomAppearance()
      expect(colorIds.has(picked.color)).toBe(true)
      expect(shapeIds.has(picked.shape)).toBe(true)
      expect(effectIds.has(picked.style)).toBe(true)
      expect(eyeIds.has(picked.eyes)).toBe(true)
      expect(picked.followState).toBe(true)
      expect(normalizeAppearance(picked)).toEqual(picked)
      seen.add(JSON.stringify(picked))
    }
    expect(seen.size).toBeGreaterThan(1)
  })

  it('renders custom bot avatar image in BotAvatar and falls back to SVG on error', async () => {
    const validId = 'a'.repeat(48)
    expect(normalizeAppearance({ imageId: validId }).imageId).toBe(validId)
    expect(normalizeAppearance({ imageId: 'not-hex' }).imageId).toBeUndefined()

    const wrapper = mount(BotAvatar, {
      props: {
        id: 'b1',
        appearance: { color: 'blue', shape: 'square', style: 'volume', eyes: 'round', imageId: validId },
      },
    })

    const img = wrapper.find('.bot-avatar-custom > img')
    expect(img.exists()).toBe(true)
    expect(img.attributes('src')).toBe(`/api/avatars/${validId}`)
    expect(wrapper.find('svg').exists()).toBe(false)

    await img.trigger('error')
    await flushPromises()
    expect(wrapper.find('.bot-avatar-custom').exists()).toBe(false)
    expect(wrapper.find('.bot-creature > svg').exists()).toBe(true)

    wrapper.unmount()
  })

  it('uploads custom bot avatar and resets to preset in AppearanceEditor', async () => {
    const uploadedId = 'b'.repeat(48)
    setCsrfProvider(() => 'csrf-avatar')
    const createUrlSpy = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:avatar-preview')
    const revokeUrlSpy = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(
        JSON.stringify({
          id: uploadedId,
          name: 'custom.png',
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
      const wrapper = mount(AppearanceEditor, {
        props: {
          modelValue: { color: 'mint', shape: 'round', style: 'volume', eyes: 'round', followState: true },
        },
      })

      const tabs = wrapper.findAll('.appearance-source-bar [role="tab"]')
      expect(tabs).toHaveLength(2)
      await tabs[1]!.trigger('click')
      expect(wrapper.find('.custom-avatar-panel').exists()).toBe(true)

      const file = new File([new Uint8Array([137, 80, 78, 71])], 'custom.png', { type: 'image/png' })
      const input = wrapper.find('.custom-avatar-panel input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
      await input.trigger('change')
      await flushPromises()

      expect(fetchMock).toHaveBeenCalledTimes(1)
      expect(String(fetchMock.mock.calls[0]?.[0])).toContain('/api/avatars?name=custom.png')
      const emitted = wrapper.emitted('update:modelValue')
      expect(emitted?.at(-1)?.[0]).toMatchObject({ imageId: uploadedId })
      expect(wrapper.find('.appearance-stage .bot-avatar-custom > img').attributes('src')).toBe(
        `/api/avatars/${uploadedId}`,
      )

      // Update prop as v-model parent would, then click "恢复预设形象".
      await wrapper.setProps({
        modelValue: { color: 'mint', shape: 'round', style: 'volume', eyes: 'round', followState: true, imageId: uploadedId },
      })
      const resetBtn = wrapper
        .findAll('.custom-avatar-actions button')
        .find((btn) => btn.text().includes('恢复预设形象'))
      expect(resetBtn).toBeTruthy()
      await resetBtn!.trigger('click')
      await flushPromises()

      expect(wrapper.emitted('update:modelValue')?.at(-1)?.[0]).not.toHaveProperty('imageId')
      expect(wrapper.find('.appearance-stage .bot-creature > svg').exists()).toBe(true)
      wrapper.unmount()
    } finally {
      createUrlSpy.mockRestore()
      revokeUrlSpy.mockRestore()
      setCsrfProvider(() => undefined)
      vi.unstubAllGlobals()
    }
  })
})
