import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import BotAvatar from '@/components/bot/BotAvatar.vue'
import { BOT_COLORS, BOT_EFFECTS, BOT_EYES, BOT_SHAPES } from '@/constants/appearance'
import { creatureSVG, normalizeAppearance, randomAppearance, resolveEyes } from '@/utils/avatarSvg'

describe('bot appearance helpers', () => {
  it('normalizes invalid or missing appearance properties to safe defaults', () => {
    expect(normalizeAppearance(null)).toEqual({
      color: 'blue',
      shape: 'square',
      style: 'volume',
      eyes: 'natural',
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
        eyes: 'sparkle',
        followState: true,
      }),
    ).toEqual({
      color: 'lavender',
      shape: 'cat',
      style: 'volume',
      eyes: 'sparkle',
      followState: true,
    })
  })

  it('resolves expressions based on state and followState preference', () => {
    expect(resolveEyes('natural', 'working', true)).toBe('focused')
    expect(resolveEyes('natural', 'waiting', true)).toBe('curious')
    expect(resolveEyes('natural', 'paused', true)).toBe('sleepy')
    expect(resolveEyes('wink', 'working', true)).toBe('wink')
    expect(resolveEyes('wink', 'success', true)).toBe('happy')
    expect(resolveEyes('wink', 'error', true)).toBe('concerned')
    expect(resolveEyes('wink', 'success', false)).toBe('wink')
  })

  it('generates V2 3D clay and flat SVG markup across 18 colors and 12 shapes', () => {
    expect(BOT_COLORS).toHaveLength(18)
    expect(BOT_SHAPES).toHaveLength(12)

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
      { color: 'yellow', shape: 'capsule', style: 'flat', eyes: 'calm' },
      { state: 'idle', uniqueId: 'avatar-flat' },
    )
    expect(brightFlatSvg).not.toContain('<radialGradient')
    expect(brightFlatSvg).toContain('#13222E')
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
})
