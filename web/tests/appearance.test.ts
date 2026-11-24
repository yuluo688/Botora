import { describe, expect, it } from 'vitest'
import { BOT_COLORS, BOT_SHAPES } from '@/constants/appearance'
import { creatureSVG, normalizeAppearance, resolveEyes } from '@/utils/avatarSvg'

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
    expect(volumeSvg).toContain('data-effect="volume"')

    const brightFlatSvg = creatureSVG(
      { color: 'yellow', shape: 'capsule', style: 'flat', eyes: 'calm' },
      { state: 'idle', uniqueId: 'avatar-flat' },
    )
    expect(brightFlatSvg).not.toContain('<radialGradient')
    expect(brightFlatSvg).toContain('#13222E')
  })
})
