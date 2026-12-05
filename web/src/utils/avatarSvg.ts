import {
  BOT_COLORS,
  BOT_EFFECTS,
  BOT_EYES,
  BOT_SHAPES,
  type BotEyeProjection,
} from '@/constants/appearance'
import type {
  BotAppearance,
  BotEyeId,
  BotMotionState,
  NormalizedBotAppearance,
} from '@/types'

let svgSerial = 0

export function normalizeAppearance(
  value?: Partial<BotAppearance> | null,
): NormalizedBotAppearance {
  const input = value && typeof value === 'object' ? value : {}
  const rawImageId = typeof input.imageId === 'string' ? input.imageId.trim() : ''
  const imageId = /^[0-9a-f]{48}$/.test(rawImageId) ? rawImageId : undefined
  return {
    color: BOT_COLORS.some((c) => c.id === input.color) ? input.color! : 'blue',
    shape: BOT_SHAPES.some((s) => s.id === input.shape) ? input.shape! : 'square',
    style: BOT_EFFECTS.some((e) => e.id === input.style) ? input.style! : 'volume',
    eyes: BOT_EYES.some((e) => e.id === input.eyes) ? input.eyes! : 'round',
    followState: input.followState !== false,
    ...(imageId ? { imageId } : {}),
  }
}

export function avatarImageUrl(imageId: string): string {
  return `/api/avatars/${encodeURIComponent(imageId)}`
}

export function randomAppearance(): NormalizedBotAppearance {
  const pick = <T,>(items: ReadonlyArray<T>): T =>
    items[Math.floor(Math.random() * items.length)]!
  return {
    color: pick(BOT_COLORS).id,
    shape: pick(BOT_SHAPES).id,
    style: pick(BOT_EFFECTS).id,
    eyes: pick(BOT_EYES).id,
    followState: true,
  }
}

export function resolveEyes(
  eyes: BotEyeId = 'round',
  state: BotMotionState = 'idle',
  followState = true,
): BotEyeId {
  if (!followState) return eyes
  if (state === 'success') return 'wink'
  if (state === 'error') return 'concerned'
  if (eyes !== 'round') return eyes
  if (state === 'working') return 'focused'
  if (state === 'waiting') return 'curious'
  if (state === 'paused') return 'sleepy'
  return 'round'
}

const f1 = (n: number): string => n.toFixed(1)
const f2 = (n: number): string => n.toFixed(2)
const f3 = (n: number): string => n.toFixed(3)

interface SplitEyeParts {
  left: string
  right: string
  leftShadow: string
  rightShadow: string
}

function splitEyeParts(
  expression: BotEyeId,
  white: string,
  dark: string,
  y = 50,
): SplitEyeParts {
  const fillShadow = (markup: string): string =>
    markup.replaceAll(`fill="${white}"`, 'fill="__SH__"')

  const pupil = (cx: number, cy: number, r: number, hl = 1.65): string =>
    `<g data-part="pupils">` +
    `<circle cx="${f2(cx)}" cy="${f2(cy)}" r="${f2(r)}" fill="${dark}"/>` +
    `<circle cx="${f2(cx - hl * 0.82)}" cy="${f2(cy - hl * 0.82)}" r="${f2(hl)}" fill="#FFFFFF"/>` +
    `</g>`

  const crescent = (cx: number, cy: number, w = 18.0, h = 11.0): string => {
    const x0 = cx - w / 2
    const x1 = cx + w / 2
    const topY = cy - h * 0.65
    const midY = cy + h * 0.26
    const botY = cy - h * 0.2
    return (
      `<path d="M${f1(x0)} ${f1(midY)}C${f1(cx - w * 0.26)} ${f1(topY)} ${f1(cx + w * 0.26)} ${f1(topY)} ${f1(x1)} ${f1(midY)}` +
      `C${f1(cx + w * 0.42)} ${f1(midY + 1.9)} ${f1(cx + w * 0.36)} ${f1(midY + 1.9)} ${f1(cx + w * 0.3)} ${f1(midY + 0.6)}` +
      `C${f1(cx + w * 0.14)} ${f1(botY)} ${f1(cx - w * 0.14)} ${f1(botY)} ${f1(cx - w * 0.3)} ${f1(midY + 0.6)}` +
      `C${f1(cx - w * 0.36)} ${f1(midY + 1.9)} ${f1(cx - w * 0.42)} ${f1(midY + 1.9)} ${f1(x0)} ${f1(midY)}Z" fill="${white}"/>`
    )
  }

  switch (expression) {
    case 'focused': {
      const lw = `<path d="M27.0 ${f1(y - 3.4)} C27.0 ${f1(y - 5.2)} 28.5 ${f1(y - 5.8)} 30.5 ${f1(y - 5.3)} L44.2 ${f1(y - 2.1)} C45.2 ${f1(y - 1.8)} 45.6 ${f1(y - 0.8)} 45.6 ${f1(y + 0.8)} C45.6 ${f1(y + 10.5)} 27.0 ${f1(y + 10.5)} 27.0 ${f1(y + 0.8)} Z" fill="${white}"/>`
      const rw = `<path d="M73.0 ${f1(y - 3.4)} C73.0 ${f1(y - 5.2)} 71.5 ${f1(y - 5.8)} 69.5 ${f1(y - 5.3)} L55.8 ${f1(y - 2.1)} C54.8 ${f1(y - 1.8)} 54.4 ${f1(y - 0.8)} 54.4 ${f1(y + 0.8)} C54.4 ${f1(y + 10.5)} 73.0 ${f1(y + 10.5)} 73.0 ${f1(y + 0.8)} Z" fill="${white}"/>`
      return {
        left: lw + pupil(37.5, y + 2.2, 3.9, 1.45),
        right: rw + pupil(62.5, y + 2.2, 3.9, 1.45),
        leftShadow: fillShadow(lw),
        rightShadow: fillShadow(rw),
      }
    }
    case 'curious': {
      const lw = `<ellipse cx="35.5" cy="${f1(y + 2.0)}" rx="7.0" ry="7.6" fill="${white}"/>`
      const rb = `<path d="M57.0 ${f1(y - 15.2)} Q64.5 ${f1(y - 19.8)} 72.5 ${f1(y - 14.6)}" stroke="${white}" stroke-width="3.2" stroke-linecap="round" stroke-linejoin="round" fill="none"/>`
      const rw = `<ellipse cx="64.5" cy="${f1(y - 0.5)}" rx="9.0" ry="10.2" fill="${white}"/>`
      return {
        left: lw + pupil(37.2, y + 0.8, 3.6, 1.4),
        right: rb + rw + pupil(66.2, y - 2.1, 4.3, 1.6),
        leftShadow: fillShadow(lw),
        rightShadow: fillShadow(rw),
      }
    }
    case 'sleepy': {
      const lw = `<path d="M26.8 ${f1(y + 0.4)} Q36.0 ${f1(y + 1.6)} 45.2 ${f1(y + 0.4)} C45.2 ${f1(y + 9.8)} 26.8 ${f1(y + 9.8)} 26.8 ${f1(y + 0.4)} Z" fill="${white}"/>`
      const rw = `<path d="M54.8 ${f1(y + 0.4)} Q64.0 ${f1(y + 1.6)} 73.2 ${f1(y + 0.4)} C73.2 ${f1(y + 9.8)} 54.8 ${f1(y + 9.8)} 54.8 ${f1(y + 0.4)} Z" fill="${white}"/>`
      const lp = `<g data-part="pupils"><path d="M31.6 ${f1(y + 1.2)} A4.4 4.4 0 0 0 40.4 ${f1(y + 1.2)} Z" fill="${dark}"/></g>`
      const rp = `<g data-part="pupils"><path d="M59.6 ${f1(y + 1.2)} A4.4 4.4 0 0 0 68.4 ${f1(y + 1.2)} Z" fill="${dark}"/></g>`
      return { left: lw + lp, right: rw + rp, leftShadow: fillShadow(lw), rightShadow: fillShadow(rw) }
    }
    case 'surprised': {
      const lb = `<path d="M29.0 ${f1(y - 14.0)} Q36.0 ${f1(y - 18.0)} 43.0 ${f1(y - 14.0)}" stroke="${white}" stroke-width="3.0" stroke-linecap="round" fill="none"/>`
      const rb = `<path d="M57.0 ${f1(y - 14.0)} Q64.0 ${f1(y - 18.0)} 71.0 ${f1(y - 14.0)}" stroke="${white}" stroke-width="3.0" stroke-linecap="round" fill="none"/>`
      const lw = `<ellipse cx="36.0" cy="${f1(y + 1.2)}" rx="9.0" ry="10.8" fill="${white}"/>`
      const rw = `<ellipse cx="64.0" cy="${f1(y + 1.2)}" rx="9.0" ry="10.8" fill="${white}"/>`
      return {
        left: lb + lw + pupil(36.0, y + 1.2, 3.3, 1.35),
        right: rb + rw + pupil(64.0, y + 1.2, 3.3, 1.35),
        leftShadow: fillShadow(lw),
        rightShadow: fillShadow(rw),
      }
    }
    case 'wink': {
      const lc = crescent(35.0, y + 2.5, 18.4, 10.2)
      const rw = `<ellipse cx="64.5" cy="${f1(y)}" rx="8.8" ry="9.6" fill="${white}"/>`
      return {
        left: lc,
        right: rw + pupil(64.0, y + 0.5, 4.6, 1.7),
        leftShadow: fillShadow(lc),
        rightShadow: fillShadow(rw),
      }
    }
    case 'sideeye': {
      const lw = `<path d="M26.5 ${f1(y - 1.6)} C26.5 ${f1(y - 3.0)} 27.6 ${f1(y - 3.6)} 29.2 ${f1(y - 3.6)} H42.8 C44.4 ${f1(y - 3.6)} 45.5 ${f1(y - 3.0)} 45.5 ${f1(y - 1.6)} V${f1(y + 0.8)} C45.5 ${f1(y + 9.5)} 26.5 ${f1(y + 9.5)} 26.5 ${f1(y + 0.8)} Z" fill="${white}"/>`
      const rw = `<path d="M54.5 ${f1(y - 1.6)} C54.5 ${f1(y - 3.0)} 55.6 ${f1(y - 3.6)} 57.2 ${f1(y - 3.6)} H70.8 C72.4 ${f1(y - 3.6)} 73.5 ${f1(y - 3.0)} 73.5 ${f1(y - 1.6)} V${f1(y + 0.8)} C73.5 ${f1(y + 9.5)} 54.5 ${f1(y + 9.5)} 54.5 ${f1(y + 0.8)} Z" fill="${white}"/>`
      return {
        left: lw + pupil(41.2, y + 1.5, 3.7, 1.35),
        right: rw + pupil(69.2, y + 1.5, 3.7, 1.35),
        leftShadow: fillShadow(lw),
        rightShadow: fillShadow(rw),
      }
    }
    case 'playful': {
      const lw = `<ellipse cx="35.0" cy="${f1(y)}" rx="8.6" ry="9.6" fill="${white}"/>`
      const rx = `<path d="M71.5 ${f1(y - 5.8)} Q59.5 ${f1(y - 1.2)} 57.5 ${f1(y + 0.2)} Q59.5 ${f1(y + 1.6)} 71.5 ${f1(y + 6.2)}" stroke="${white}" stroke-width="4.1" stroke-linecap="round" stroke-linejoin="round" fill="none"/>`
      return {
        left: lw + pupil(36.5, y - 0.8, 4.5, 1.65),
        right: rx,
        leftShadow: fillShadow(lw),
        rightShadow: rx.replaceAll(`stroke="${white}"`, 'stroke="__SH__"'),
      }
    }
    case 'concerned': {
      const lb = `<path d="M28.2 ${f1(y - 10.4)} Q34.5 ${f1(y - 11.8)} 41.2 ${f1(y - 14.8)}" stroke="${white}" stroke-width="3.0" stroke-linecap="round" fill="none"/>`
      const rb = `<path d="M71.8 ${f1(y - 10.4)} Q65.5 ${f1(y - 11.8)} 58.8 ${f1(y - 14.8)}" stroke="${white}" stroke-width="3.0" stroke-linecap="round" fill="none"/>`
      const lw = `<path d="M28.2 ${f1(y - 1.2)} C31.0 ${f1(y - 7.6)} 44.0 ${f1(y - 8.8)} 44.0 ${f1(y + 0.5)} C44.0 ${f1(y + 9.0)} 28.2 ${f1(y + 9.0)} 28.2 ${f1(y - 1.2)} Z" fill="${white}"/>`
      const rw = `<path d="M71.8 ${f1(y - 1.2)} C69.0 ${f1(y - 7.6)} 56.0 ${f1(y - 8.8)} 56.0 ${f1(y + 0.5)} C56.0 ${f1(y + 9.0)} 71.8 ${f1(y + 9.0)} 71.8 ${f1(y - 1.2)} Z" fill="${white}"/>`
      return {
        left: lb + lw + pupil(37.4, y - 0.2, 4.1, 1.65),
        right: rb + rw + pupil(62.6, y - 0.2, 4.1, 1.65),
        leftShadow: fillShadow(lw),
        rightShadow: fillShadow(rw),
      }
    }
    case 'round':
    default: {
      const lw = `<ellipse cx="36.0" cy="${f1(y)}" rx="9.0" ry="9.6" fill="${white}"/>`
      const rw = `<ellipse cx="64.0" cy="${f1(y)}" rx="9.0" ry="9.6" fill="${white}"/>`
      return {
        left: lw + pupil(36.2, y + 0.5, 4.8, 1.8),
        right: rw + pupil(63.8, y + 0.5, 4.8, 1.8),
        leftShadow: fillShadow(lw),
        rightShadow: fillShadow(rw),
      }
    }
  }
}

function projectEyes3D(
  expression: BotEyeId,
  eyeCfg: BotEyeProjection,
  white: string,
  dark: string,
  addClayShadow: boolean,
  shadowColor = '#07131F',
): string {
  const { left, right, leftShadow, rightShadow } = splitEyeParts(
    expression,
    white,
    dark,
    50.0,
  )
  const { cx, cy, yaw, pitch, roll, scale: sc, radius: R } = eyeCfg
  const dxBase = 14.0 * sc
  const thL = -dxBase / R + yaw
  const thR = +dxBase / R + yaw
  const pxL = cx + R * Math.sin(thL)
  const pxR = cx + R * Math.sin(thR)
  const sxL = Math.max(0.68, Math.cos(thL)) * sc
  const sxR = Math.max(0.68, Math.cos(thR)) * sc
  const sy = sc
  const ra = (roll * Math.PI) / 180
  const pyL = cy + (pxL - cx) * Math.sin(ra) + pitch * 12.0
  const pyR = cy + (pxR - cx) * Math.sin(ra) + pitch * 12.0

  const shDx = yaw >= 0 ? -1.2 : 1.2
  const shDy = 2.1

  const shadows: string[] = []
  if (addClayShadow && leftShadow) {
    const s1 = leftShadow.replaceAll('__SH__', shadowColor)
    shadows.push(
      `<g opacity="0.22" transform="translate(${f2(pxL + shDx)} ${f2(pyL + shDy)}) rotate(${f1(roll)}) scale(${f3(sxL)} ${f3(sy)}) translate(-36 -50)">${s1}</g>`,
    )
  }
  if (addClayShadow && rightShadow) {
    const s2 = rightShadow.replaceAll('__SH__', shadowColor)
    shadows.push(
      `<g opacity="0.22" transform="translate(${f2(pxR + shDx)} ${f2(pyR + shDy)}) rotate(${f1(roll)}) scale(${f3(sxR)} ${f3(sy)}) translate(-64 -50)">${s2}</g>`,
    )
  }

  const eyeLayers =
    `<g transform="translate(${f2(pxL)} ${f2(pyL)}) rotate(${f1(roll)}) scale(${f3(sxL)} ${f3(sy)}) translate(-36 -50)">${left}</g>` +
    `<g transform="translate(${f2(pxR)} ${f2(pyR)}) rotate(${f1(roll)}) scale(${f3(sxR)} ${f3(sy)}) translate(-64 -50)">${right}</g>`

  return (
    `<g data-part="expression" data-expression="${expression}">` +
    shadows.join('') +
    `<g data-part="eyes">${eyeLayers}</g>` +
    `</g>`
  )
}

export interface CreatureSvgOptions {
  state?: BotMotionState
  uniqueId?: string
  theme?: 'light' | 'dark'
}

export function creatureSVG(
  appearance?: Partial<BotAppearance> | null,
  options: CreatureSvgOptions = {},
): string {
  const a = normalizeAppearance(appearance)
  const color = BOT_COLORS.find((c) => c.id === a.color) ?? BOT_COLORS[0]
  const shape = BOT_SHAPES.find((s) => s.id === a.shape) ?? BOT_SHAPES[0]
  const state = options.state ?? 'idle'
  const theme = options.theme ?? 'dark'
  const flat = a.style === 'flat'
  const id = options.uniqueId || `creature-${++svgSerial}`
  const expression = resolveEyes(a.eyes, state, a.followState)
  const pose = state === 'working' ? 'translate(0 -1.5) rotate(-1.5 50 78)' : ''

  if (flat) {
    const ink = color.darkInk ? '#13222E' : '#FFFFFF'
    const eyes = projectEyes3D(expression, shape.eye, ink, color.hex, false)
    const body = `<path data-part="surface" d="${shape.path}" fill="${color.hex}"/>`
    const bodyTransform = pose ? ` transform="${pose}"` : ''
    return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="100" height="100" fill="none" aria-hidden="true" data-effect="${a.style}" data-eyes="${a.eyes}" data-follow-state="${a.followState}"><g data-part="body"${bodyTransform}>${body}<g data-part="gaze">${eyes}</g></g></svg>`
  }

  const [sxC, syC, sRx, sRy] = shape.shadow
  const light = theme === 'light'
  const [gradX, gradY, gradR] = shape.grad

  // G+ Titanium hairline precision style: dark mode uses subtle translucent glass interior tint;
  // light mode uses frosted clay-tint volume so avatars remain vibrant and legible on bright surfaces.
  const defs = light
    ? `<defs>` +
      `<radialGradient id="${id}" cx=".5" cy=".5" r=".5">` +
      `<stop offset="0" stop-color="${color.hi}" stop-opacity=".28"/>` +
      `<stop offset=".58" stop-color="${color.mid}" stop-opacity=".10"/>` +
      `<stop offset="1" stop-color="${color.mid}" stop-opacity="0"/>` +
      `</radialGradient>` +
      `<linearGradient id="${id}-sd" x1="12%" y1="8%" x2="88%" y2="92%">` +
      `<stop offset="0" stop-color="#FFFFFF" stop-opacity=".82"/>` +
      `<stop offset=".52" stop-color="${color.rim}" stop-opacity=".75"/>` +
      `<stop offset="1" stop-color="${color.side}" stop-opacity=".58"/>` +
      `</linearGradient>` +
      `<radialGradient id="${id}-hl" cx="${gradX}" cy="${gradY}" r="${gradR}">` +
      `<stop offset="0" stop-color="${color.hi}" stop-opacity=".96"/>` +
      `<stop offset=".58" stop-color="${color.mid}" stop-opacity=".96"/>` +
      `<stop offset="1" stop-color="${color.lo}" stop-opacity=".98"/>` +
      `</radialGradient>` +
      `<clipPath id="${id}-clip"><path d="${shape.path}"/></clipPath>` +
      `</defs>`
    : `<defs>` +
      `<radialGradient id="${id}" cx=".5" cy=".5" r=".5">` +
      `<stop offset="0" stop-color="${color.hi}" stop-opacity=".22"/>` +
      `<stop offset=".55" stop-color="${color.mid}" stop-opacity=".08"/>` +
      `<stop offset="1" stop-color="${color.mid}" stop-opacity="0"/>` +
      `</radialGradient>` +
      `<linearGradient id="${id}-sd" x1="12%" y1="8%" x2="88%" y2="92%">` +
      `<stop offset="0" stop-color="#F2F3EE" stop-opacity=".86"/>` +
      `<stop offset=".52" stop-color="${color.rim}" stop-opacity=".68"/>` +
      `<stop offset="1" stop-color="#6E737D" stop-opacity=".34"/>` +
      `</linearGradient>` +
      `<radialGradient id="${id}-hl" cx=".36" cy=".30" r=".72">` +
      `<stop offset="0" stop-color="${color.hi}" stop-opacity=".09"/>` +
      `<stop offset=".6" stop-color="${color.mid}" stop-opacity=".04"/>` +
      `<stop offset="1" stop-color="${color.lo}" stop-opacity=".02"/>` +
      `</radialGradient>` +
      `<clipPath id="${id}-clip"><path d="${shape.path}"/></clipPath>` +
      `</defs>`

  const dropShadow = `<ellipse data-part="shadow" cx="${sxC}" cy="${syC}" rx="${sRx}" ry="${sRy}" fill="${light ? '#182018' : '#000000'}" fill-opacity="${light ? '.14' : '.18'}"/>`
  const auraHalo = `<circle cx="50" cy="50" r="44" fill="url(#${id})"/>`
  const bodySurface = `<path data-part="surface" d="${shape.path}" fill="url(#${id}-hl)" stroke="url(#${id}-sd)" stroke-width="1.55" stroke-linejoin="round" stroke-linecap="round"/>`
  const bevelLayer = shape.bevel
    ? `<path d="${shape.bevel}" stroke="${light ? '#FFFFFF' : color.hi}" stroke-opacity="${light ? '.34' : '.14'}" stroke-width="1.0" stroke-linecap="round"/>`
    : ''
  const rimLayer = `<path d="${shape.rim}" stroke="${color.rim}" stroke-opacity="${light ? '.42' : '.16'}" stroke-width="1.2" stroke-linecap="round"/>`
  const clipGroup = bevelLayer || rimLayer ? `<g clip-path="url(#${id}-clip)">${bevelLayer}${rimLayer}</g>` : ''
  const eyeWhite = light ? (color.darkInk ? '#13222E' : '#FFFFFF') : '#F2F3EE'
  const eyeDark = light && color.darkInk ? color.hex : '#13222E'
  const eyes = projectEyes3D(
    expression,
    shape.eye,
    eyeWhite,
    eyeDark,
    light && !color.darkInk,
    light ? color.side : '#07131F',
  )
  const bodyTransform = pose ? ` transform="${pose}"` : ''

  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="100" height="100" fill="none" aria-hidden="true" data-effect="${a.style}" data-eyes="${a.eyes}" data-follow-state="${a.followState}">${defs}${dropShadow}${auraHalo}<g data-part="body"${bodyTransform}>${bodySurface}${clipGroup}<g data-part="gaze">${eyes}</g></g></svg>`
}
