import { describe, expect, it } from 'vitest'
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
        shape: 'star' as never,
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

  it('generates SVG markup with unique gradient IDs and light/dark contrast ink', () => {
    const volumeSvg = creatureSVG(
      { color: 'yellow', shape: 'round', style: 'volume', eyes: 'round' },
      { state: 'working', uniqueId: 'avatar-42' },
    )
    expect(volumeSvg).toContain('<radialGradient id="avatar-42"')
    expect(volumeSvg).toContain('clipPath id="avatar-42-clip"')
    expect(volumeSvg).toContain('data-effect="volume"')

    const brightFlatSvg = creatureSVG(
      { color: 'yellow', shape: 'capsule', style: 'flat', eyes: 'calm' },
      { state: 'idle', uniqueId: 'avatar-flat' },
    )
    expect(brightFlatSvg).not.toContain('<radialGradient')
    expect(brightFlatSvg).toContain('#172B32')
  })
})
