import { BOT_COLORS, BOT_EFFECTS, BOT_EYES, BOT_SHAPES } from '@/constants/appearance'
import type {
  BotAppearance,
  BotEyeId,
  BotMotionState,
  NormalizedBotAppearance,
} from '@/types'

export function normalizeAppearance(value?: Partial<BotAppearance> | null): NormalizedBotAppearance {
  const input = value && typeof value === 'object' ? value : {}
  return {
    color: BOT_COLORS.some((c) => c.id === input.color) ? input.color! : 'blue',
    shape: BOT_SHAPES.some((s) => s.id === input.shape) ? input.shape! : 'square',
    style: BOT_EFFECTS.some((e) => e.id === input.style) ? input.style! : 'volume',
    eyes: BOT_EYES.some((e) => e.id === input.eyes) ? input.eyes! : 'natural',
    followState: input.followState !== false,
  }
}

export function resolveEyes(
  eyes: BotEyeId = 'natural',
  state: BotMotionState = 'idle',
  followState = true,
): BotEyeId {
  if (!followState) return eyes
  if (state === 'success') return 'happy'
  if (state === 'error') return 'concerned'
  if (eyes !== 'natural') return eyes
  if (state === 'working') return 'focused'
  if (state === 'waiting') return 'curious'
  if (state === 'paused') return 'sleepy'
  return 'natural'
}

function mixHex(hex: string, to: number, amount: number): string {
  return (
    '#' +
    [1, 3, 5]
      .map((i) =>
        Math.round(parseInt(hex.slice(i, i + 2), 16) * (1 - amount) + to * amount)
          .toString(16)
          .padStart(2, '0'),
      )
      .join('')
  )
}

function expressionSVG(expression: BotEyeId, y: number, ink: string): string {
  const dark = '#192C37'
  const white = '#FFF4DF'
  const oval = (x: number, cy: number, rx: number, ry: number, fill = ink) =>
    `<ellipse cx="${x}" cy="${cy}" rx="${rx}" ry="${ry}" fill="${fill}"/>`
  const line = (d: string, width = 3.8) =>
    `<path d="${d}" stroke="${ink}" stroke-width="${width}" stroke-linecap="round" stroke-linejoin="round"/>`
  const pupils = (left: [number, number], right: [number, number], r = 2.8) =>
    `<g data-part="pupils">${oval(left[0], left[1], r, r, dark)}${oval(right[0], right[1], r, r, dark)}</g>`
  const open = (rx = 7, ry = 9, lx = 37, ly = y, rxPos = 63, ryPos = y) =>
    oval(lx, ly, rx, ry, white) + oval(rxPos, ryPos, rx, ry, white)

  let eyes = ''
  let brows = ''
  switch (expression) {
    case 'round':
      eyes = open(8.8, 9) + pupils([37, y + 1], [63, y + 1], 3.5)
      break
    case 'bean':
      eyes = `<path d="M30 ${y - 5} C28 ${y - 12} 39 ${y - 15} 43 ${y - 7} C48 ${y + 3} 40 ${y + 13} 33 ${y + 8} C29 ${y + 5} 31 ${y} 30 ${y - 5}Z M58 ${y - 5} C56 ${y - 12} 67 ${y - 15} 71 ${y - 7} C76 ${y + 3} 68 ${y + 13} 61 ${y + 8} C57 ${y + 5} 59 ${y} 58 ${y - 5}Z" fill="${ink}"/>`
      break
    case 'slim':
      eyes = oval(39, y, 2.8, 11) + oval(61, y, 2.8, 11)
      break
    case 'dot':
      eyes = oval(36, y + 2, 4, 4) + oval(64, y + 2, 4, 4)
      break
    case 'focused':
      eyes =
        `<path d="M29 ${y - 3} H45 V${y + 1} C45 ${y + 13} 29 ${y + 13} 29 ${y + 1}Z M55 ${y - 3} H71 V${y + 1} C71 ${y + 13} 55 ${y + 13} 55 ${y + 1}Z" fill="${white}"/>` +
        pupils([38, y + 3], [64, y + 3], 3.1)
      break
    case 'curious':
      eyes =
        oval(36, y + 2, 6.2, 7, white) +
        oval(64, y - 2, 8.1, 10.5, white) +
        pupils([37, y + 1], [65, y - 3], 2.8)
      brows = line(`M58 ${y - 18} Q65 ${y - 22} 72 ${y - 17}`, 2.8)
      break
    case 'happy':
      eyes = line(`M28 ${y + 3} Q36 ${y - 12} 44 ${y + 3} M56 ${y + 3} Q64 ${y - 12} 72 ${y + 3}`, 4.5)
      break
    case 'sleepy':
      eyes =
        `<path d="M28 ${y + 1} H44 Q43 ${y + 10} 36 ${y + 10} Q29 ${y + 10} 28 ${y + 1}Z M56 ${y + 1} H72 Q71 ${y + 10} 64 ${y + 10} Q57 ${y + 10} 56 ${y + 1}Z" fill="${white}"/>` +
        pupils([36, y + 5], [64, y + 5], 2.4)
      break
    case 'surprised':
      eyes = open(9.6, 12) + pupils([37, y], [63, y], 2.7)
      break
    case 'wink':
      eyes =
        line(`M28 ${y + 1} Q36 ${y + 7} 44 ${y - 1}`, 4.2) +
        oval(64, y, 7, 9, white) +
        `<g data-part="pupils">${oval(65, y, 3, 3, dark)}</g>`
      break
    case 'sideeye':
      eyes = open(8.2, 8) + pupils([41, y], [67, y], 3.3)
      break
    case 'sparkle':
      eyes = `<path d="M36 ${y - 12} L39 ${y - 3} L47 ${y} L39 ${y + 3} L36 ${y + 12} L33 ${y + 3} L25 ${y} L33 ${y - 3}Z M64 ${y - 12} L67 ${y - 3} L75 ${y} L67 ${y + 3} L64 ${y + 12} L61 ${y + 3} L53 ${y} L61 ${y - 3}Z" fill="${ink}"/>`
      break
    case 'playful':
      eyes =
        oval(35, y - 2, 6.5, 9.5, white) +
        `<g data-part="pupils">${oval(34, y - 3, 2.8, 2.8, dark)}</g>` +
        line(`M56 ${y + 4} Q64 ${y - 7} 72 ${y + 2}`, 4.2)
      break
    case 'calm':
      eyes = line(`M29 ${y + 1} H43 M57 ${y + 1} H71`, 4.5)
      break
    case 'concerned':
      eyes = open(6.5, 8) + pupils([37, y - 1], [63, y - 1], 2.8)
      brows = line(`M28 ${y - 13} L43 ${y - 18} M57 ${y - 18} L72 ${y - 13}`, 3)
      break
    default:
      eyes = oval(37, y, 5.3, 9) + oval(63, y, 5.3, 9)
  }
  return `<g data-part="expression" data-expression="${expression}">${brows}<g data-part="eyes">${eyes}</g></g>`
}

let svgSerial = 0

export interface CreatureSvgOptions {
  pose?: string
  state?: BotMotionState
  uniqueId?: string
}

export function creatureSVG(
  appearance?: Partial<BotAppearance> | null,
  options: CreatureSvgOptions = {},
): string {
  const a = normalizeAppearance(appearance)
  const color = BOT_COLORS.find((c) => c.id === a.color) ?? BOT_COLORS[0]
  const shape = BOT_SHAPES.find((s) => s.id === a.shape) ?? BOT_SHAPES[0]
  const id = options.uniqueId || `creature-${++svgSerial}`
  const pose = options.pose === 'working' ? 'translate(0 -1.5) rotate(-1.5 50 78)' : ''
  const state: BotMotionState = options.state ?? (options.pose === 'working' ? 'working' : 'idle')
  const expression = resolveEyes(a.eyes, state, a.followState)
  const flat = a.style === 'flat'
  const brightness = [1, 3, 5]
    .map((i) => parseInt(color.hex.slice(i, i + 2), 16))
    .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0)
  const ink = flat && brightness > 155 ? '#172B32' : '#FFF3D9'
  const defs = flat
    ? ''
    : `<defs><radialGradient id="${id}" cx=".28" cy=".2" r=".95"><stop stop-color="${mixHex(color.hex, 255, 0.34)}"/><stop offset=".52" stop-color="${color.hex}"/><stop offset="1" stop-color="${mixHex(color.hex, 0, 0.26)}"/></radialGradient><clipPath id="${id}-clip"><path d="${shape.path}"/></clipPath></defs>`
  const shadow = flat ? '' : `<ellipse data-part="shadow" cx="50" cy="93" rx="25" ry="4" fill="#000000" opacity=".2"/>`
  const body = flat
    ? `<path data-part="surface" d="${shape.path}" fill="${color.hex}"/>`
    : `<path data-part="surface" d="${shape.path}" fill="url(#${id})" stroke="${mixHex(color.hex, 255, 0.2)}" stroke-width="1.2"/><g clip-path="url(#${id}-clip)"><path d="M20 30C24 16 40 14 57 16" stroke="#FFFFFF" stroke-opacity=".26" stroke-width="4" stroke-linecap="round"/><path d="M18 76C41 87 67 85 83 69" stroke="${mixHex(color.hex, 0, 0.3)}" stroke-opacity=".16" stroke-width="5" stroke-linecap="round"/></g>`
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="100" height="100" fill="none" aria-hidden="true" data-effect="${a.style}" data-eyes="${a.eyes}" data-follow-state="${a.followState}">${defs}${shadow}<g data-part="body" transform="${pose}">${body}<g data-part="gaze">${expressionSVG(expression, shape.eyeY, ink)}</g></g></svg>`
}
