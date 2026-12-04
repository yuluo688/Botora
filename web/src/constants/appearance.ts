import { translate, type MessageKey } from '@/composables/useLocale'
import type {
  BotColorId,
  BotEffectId,
  BotEyeId,
  BotMotionState,
  BotShapeId,
} from '@/types'

export interface BotColorDef {
  id: BotColorId
  name: string
  hex: string
  hi: string
  mid: string
  lo: string
  side: string
  rim: string
  darkInk: boolean
}

export interface BotEyeProjection {
  cx: number
  cy: number
  yaw: number
  pitch: number
  roll: number
  scale: number
  radius: number
}

export interface BotShapeDef {
  id: BotShapeId
  name: string
  poseLabel: string
  note: string
  path: string
  sideGrad: readonly [string, string, string, string, number, number]
  bevel: string | null
  grad: readonly [number, number, number]
  sheen: readonly [number, number, number, number, number]
  rim: string
  shadow: readonly [number, number, number, number]
  eye: BotEyeProjection
}

export const BOT_COLORS: ReadonlyArray<BotColorDef> = [
  // Row 1: Bright & Playful
  { id: 'blue', name: '天蓝', hex: '#369CE8', hi: '#7CC8FF', mid: '#369CE8', lo: '#1D66B0', side: '#134785', rim: '#9AD9FF', darkInk: false },
  { id: 'sky', name: '晴空', hex: '#2BAEEB', hi: '#7AD8FF', mid: '#2BAEEB', lo: '#1472A8', side: '#0C5482', rim: '#A2E6FF', darkInk: false },
  { id: 'teal', name: '青碧', hex: '#40B5BA', hi: '#82E2E6', mid: '#40B5BA', lo: '#1B777D', side: '#115459', rim: '#A6EEEF', darkInk: false },
  { id: 'mint', name: '薄荷', hex: '#60B79B', hi: '#9AE4CA', mid: '#60B79B', lo: '#2B7A62', side: '#1C5947', rim: '#B5EFE0', darkInk: false },
  { id: 'lime', name: '草绿', hex: '#9EC650', hi: '#C9EB82', mid: '#9EC650', lo: '#5E861D', side: '#446410', rim: '#D9F39E', darkInk: true },
  { id: 'yellow', name: '明黄', hex: '#E8C65B', hi: '#F9E28E', mid: '#E8C65B', lo: '#B0841A', side: '#85610B', rim: '#FDECAD', darkInk: true },
  { id: 'orange', name: '橙子', hex: '#E8A349', hi: '#FACA80', mid: '#E8A349', lo: '#AE6218', side: '#82450A', rim: '#FFDAA2', darkInk: false },
  { id: 'red', name: '珊瑚', hex: '#EF665C', hi: '#FFA099', mid: '#EF665C', lo: '#B53536', side: '#882022', rim: '#FFB9B3', darkInk: false },
  { id: 'pink', name: '莓粉', hex: '#DA7BAE', hi: '#F8ADD6', mid: '#DA7BAE', lo: '#993D6F', side: '#732550', rim: '#FFC7E6', darkInk: false },
  // Row 2: Rich / Deep / Earthy / Neutral
  { id: 'navy', name: '藏青', hex: '#3B529E', hi: '#7088D6', mid: '#3B529E', lo: '#1D2C66', side: '#121C47', rim: '#8FA5EA', darkInk: false },
  { id: 'indigo', name: '靛蓝', hex: '#7A85E8', hi: '#B2B9FF', mid: '#7A85E8', lo: '#4852B3', side: '#30388A', rim: '#CBD0FF', darkInk: false },
  { id: 'purple', name: '星紫', hex: '#9164F4', hi: '#BEA0FF', mid: '#9164F4', lo: '#5B32BA', side: '#3F1E8E', rim: '#D4BDFF', darkInk: false },
  { id: 'lavender', name: '香芋', hex: '#B183E8', hi: '#D7B9FF', mid: '#B183E8', lo: '#7447B3', side: '#522D8A', rim: '#E6D1FF', darkInk: false },
  { id: 'blush', name: '蜜桃', hex: '#EE8CA8', hi: '#FFBACD', mid: '#EE8CA8', lo: '#B34B69', side: '#87304A', rim: '#FFD4E0', darkInk: true },
  { id: 'crimson', name: '酒红', hex: '#A8384B', hi: '#D6687A', mid: '#A8384B', lo: '#6E1828', side: '#4D0E1A', rim: '#E68897', darkInk: false },
  { id: 'caramel', name: '焦糖', hex: '#926242', hi: '#C4916E', mid: '#926242', lo: '#5C371E', side: '#3E2210', rim: '#D9AC8E', darkInk: false },
  { id: 'sand', name: '麦杏', hex: '#CEB68B', hi: '#ECDCBA', mid: '#CEB68B', lo: '#947B52', side: '#705934', rim: '#F7EAD0', darkInk: true },
  { id: 'silver', name: '云灰', hex: '#A3A8B2', hi: '#D0D5DE', mid: '#A3A8B2', lo: '#676D77', side: '#4B5059', rim: '#E2E6EE', darkInk: true },
]

export const BOT_SHAPES: ReadonlyArray<BotShapeDef> = [
  {
    id: 'square',
    name: '方糖',
    poseLabel: '右前 3/4 立体方盒',
    note: '柔和过渡左侧厚边，圆润倒角看向右前',
    path: 'M17.68 18.28C20.10 15.32 27.28 12.90 34.00 12.78L63.00 12.24C70.28 12.11 78.53 14.11 81.76 16.80L82.24 17.20C85.47 19.89 87.91 27.28 87.79 34.00L87.23 66.00C87.10 73.28 84.25 80.90 80.76 83.32L80.24 83.68C76.75 86.10 68.73 87.69 62.02 87.30L34.98 85.70C28.27 85.31 20.68 82.68 17.72 79.72L17.28 79.28C14.32 76.32 12.10 69.16 12.22 63.00L12.76 36.00C12.89 29.28 14.90 21.68 17.32 18.72L17.68 18.28Z',
    sideGrad: ['0%', '35%', '45%', '65%', 0.42, 0.08],
    bevel: 'M28 19 C24 38 24 62 29 80',
    grad: [0.56, 0.25, 0.85],
    sheen: [56, 26, 20, 11, -6],
    rim: 'M28 80 C48 88 70 86 84 77',
    shadow: [50, 92.5, 27, 4.0],
    eye: { cx: 57.5, cy: 48.0, yaw: 0.25, pitch: 0.0, roll: 1.5, scale: 0.9, radius: 32.0 },
  },
  {
    id: 'round',
    name: '圆团',
    poseLabel: '正视饱满立体球',
    note: '无接缝磨砂粘土球体，正前方亲和注视',
    path: 'M50.00 10.50C71.26 10.50 88.50 27.74 88.50 49.00C88.50 70.26 71.26 87.50 50.00 87.50C28.74 87.50 11.50 70.26 11.50 49.00C11.50 27.74 28.74 10.50 50.00 10.50Z',
    sideGrad: ['35%', '100%', '40%', '55%', 0.34, 0.06],
    bevel: null,
    grad: [0.36, 0.24, 0.82],
    sheen: [37, 25, 19, 10, -24],
    rim: 'M23 76 C41 86 63 86 79 73',
    shadow: [50, 92.5, 22, 3.8],
    eye: { cx: 50.0, cy: 48.0, yaw: 0.0, pitch: -0.04, roll: 0.0, scale: 0.96, radius: 34.0 },
  },
  {
    id: 'capsule',
    name: '胶囊',
    poseLabel: '微倾悬浮软胶囊',
    note: '轻轻仰起 -3°，圆润枕状粘土体积',
    path: 'M91.94 47.80C92.23 53.37 91.94 60.46 90.79 64.62C89.65 68.78 87.77 70.56 85.06 72.76C82.35 74.95 80.11 76.50 74.53 77.78C68.95 79.07 59.27 80.06 51.60 80.46C43.93 80.86 34.19 80.89 28.51 80.19C22.83 79.50 20.44 78.19 17.51 76.30C14.59 74.40 12.53 72.82 10.96 68.80C9.38 64.79 8.35 57.77 8.06 52.20C7.77 46.63 8.06 39.54 9.21 35.38C10.35 31.22 12.23 29.44 14.94 27.24C17.65 25.05 19.89 23.50 25.47 22.22C31.05 20.93 40.73 19.94 48.40 19.54C56.07 19.14 65.81 19.11 71.49 19.81C77.17 20.50 79.56 21.81 82.49 23.70C85.41 25.60 87.47 27.18 89.04 31.20C90.62 35.21 91.65 42.23 91.94 47.80Z',
    sideGrad: ['48%', '100%', '50%', '54%', 0.36, 0.08],
    bevel: null,
    grad: [0.35, 0.24, 0.85],
    sheen: [36, 29, 20, 8, -14],
    rim: 'M19 73 C40 81 64 80 83 70',
    shadow: [50, 91.5, 27, 3.8],
    eye: { cx: 49.0, cy: 49.0, yaw: -0.08, pitch: -0.03, roll: -3.0, scale: 0.92, radius: 34.0 },
  },
  {
    id: 'triangle',
    name: '三角',
    poseLabel: '右转 3/4 立体饭团',
    note: '锥顶柔偏，右侧斜坡紧致阴影、眼眶微收',
    path: 'M45.0 12.0 C51.8 12.0 57.6 17.0 64.6 28.0 L84.8 59.0 C89.8 67.2 89.2 76.0 83.2 81.5 C77.5 86.5 67.5 87.5 52.0 87.5 C31.0 87.5 17.5 85.2 13.0 78.5 C8.8 72.2 11.2 63.0 18.2 50.5 L34.6 21.5 C38.4 14.8 41.2 12.0 45.0 12.0 Z',
    sideGrad: ['100%', '52%', '58%', '45%', 0.4, 0.1],
    bevel: null,
    grad: [0.33, 0.28, 0.85],
    sheen: [37, 35, 11, 6, -44],
    rim: 'M18 79 C38 87 64 87 82 78',
    shadow: [50, 92.5, 28, 3.9],
    eye: { cx: 54.5, cy: 59.0, yaw: 0.26, pitch: 0.0, roll: 2.5, scale: 0.82, radius: 29.0 },
  },
  {
    id: 'hexagon',
    name: '六边',
    poseLabel: '左转 3/4 宝石六边形',
    note: '标准六角 3/4 透视转体，右侧自然渐变收敛',
    path: 'M34.58 17.45C40.62 14.00 49.56 13.65 55.85 16.63L72.06 24.30C77.82 27.02 82.00 33.62 82.00 40.00L82.00 59.00C82.00 65.38 77.82 71.98 72.06 74.70L55.85 82.37C49.56 85.35 40.62 85.00 34.58 81.55L24.79 75.95C18.24 72.21 13.50 64.04 13.50 56.50L13.50 42.50C13.50 34.96 18.24 26.79 24.79 23.05L34.58 17.45Z',
    sideGrad: ['100%', '50%', '54%', '48%', 0.42, 0.1],
    bevel: 'M72 28 L72 71',
    grad: [0.34, 0.24, 0.84],
    sheen: [36, 25, 13, 6.5, -22],
    rim: 'M18 72 C34 85 55 86 71 76',
    shadow: [50, 92.5, 25, 3.8],
    eye: { cx: 44.5, cy: 49.5, yaw: -0.2, pitch: 0.0, roll: -1.5, scale: 0.88, radius: 31.0 },
  },
  {
    id: 'flower',
    name: '花朵',
    poseLabel: '正视蓬松六瓣花云',
    note: '厚实鼓泡花瓣粘土质感，柔弹无缝过渡',
    path: 'M66.75 19.99C76.39 6.59 99.92 47.35 83.50 49.00C99.92 50.65 76.39 91.41 66.75 78.01C73.53 93.05 26.47 93.05 33.25 78.01C23.61 91.41 0.08 50.65 16.50 49.00C0.08 47.35 23.61 6.59 33.25 19.99C26.47 4.95 73.53 4.95 66.75 19.99Z',
    sideGrad: ['50%', '100%', '50%', '56%', 0.32, 0.06],
    bevel: null,
    grad: [0.38, 0.24, 0.82],
    sheen: [39, 25, 16, 8.5, -20],
    rim: 'M23 76 C41 85 62 85 79 74',
    shadow: [50, 92.5, 24, 3.8],
    eye: { cx: 50.0, cy: 49.0, yaw: 0.0, pitch: 0.0, roll: 0.0, scale: 0.92, radius: 32.0 },
  },
  {
    id: 'droplet',
    name: '水滴',
    poseLabel: '左歪仰望卵石露珠',
    note: '歪头 -12° 斜倚，留出舒展眉眼边距',
    path: 'M40.12 11.54C45.34 10.43 52.45 18.21 59.00 23.37C65.55 28.54 74.82 36.88 79.43 42.54C84.04 48.21 86.54 51.94 86.67 57.36C86.80 62.79 85.30 70.18 80.21 75.09C75.12 80.01 64.61 85.05 56.13 86.86C47.66 88.66 36.00 88.32 29.35 85.90C22.70 83.48 18.33 77.34 16.24 72.33C14.16 67.32 14.92 62.90 16.83 55.85C18.74 48.80 23.81 37.41 27.70 30.03C31.58 22.64 34.91 12.65 40.12 11.54Z',
    sideGrad: ['95%', '82%', '48%', '45%', 0.36, 0.08],
    bevel: null,
    grad: [0.34, 0.25, 0.85],
    sheen: [36, 33, 11, 5.5, -45],
    rim: 'M25 80 C45 87 68 84 82 72',
    shadow: [52, 92.5, 23, 3.8],
    eye: { cx: 46.5, cy: 58.0, yaw: -0.15, pitch: -0.04, roll: -9.0, scale: 0.82, radius: 29.0 },
  },
  {
    id: 'cloud',
    name: '云朵',
    poseLabel: '微侧右倾蓬松云',
    note: '左高右舒软云轮廓，向右前方温和侧视',
    path: 'M47.0 14.5 C57.5 14.5 66.0 21.0 68.5 30.2 C80.2 30.8 88.5 38.5 89.0 49.0 C89.2 52.8 87.8 56.2 85.8 59.0 C90.0 63.2 91.2 69.5 88.0 75.5 C84.5 81.8 76.2 84.5 64.5 84.5 H31.5 C20.5 84.5 13.0 81.5 10.5 74.8 C8.0 68.5 9.8 62.2 14.2 58.2 C12.0 55.2 10.8 51.6 11.2 47.6 C11.8 37.5 19.5 30.2 29.8 29.8 C31.8 20.5 38.5 14.5 47.0 14.5 Z',
    sideGrad: ['50%', '100%', '50%', '58%', 0.34, 0.08],
    bevel: null,
    grad: [0.34, 0.24, 0.85],
    sheen: [40, 24, 14, 6.5, -16],
    rim: 'M18 78 C40 86 68 85 84 76',
    shadow: [50, 92.5, 27, 3.9],
    eye: { cx: 53.5, cy: 54.0, yaw: 0.15, pitch: 0.0, roll: 2.0, scale: 0.9, radius: 32.0 },
  },
  {
    id: 'diamond',
    name: '菱形',
    poseLabel: '歪头 3/4 棱晶钻石',
    note: '斜倾 +7° 倒角，柔和过渡左下切面厚度',
    path: 'M42.43 19.49C48.22 14.20 56.81 14.70 61.95 20.61L78.24 39.33C83.75 45.67 83.21 55.10 77.01 60.77L57.57 78.51C51.78 83.80 43.19 83.30 38.05 77.39L21.10 57.91C15.96 51.99 16.47 43.19 22.26 37.91L42.43 19.49Z',
    sideGrad: ['15%', '88%', '48%', '52%', 0.42, 0.1],
    bevel: 'M46 16 L24 49 L49 82',
    grad: [0.48, 0.26, 0.84],
    sheen: [50, 25, 11.5, 5.5, 24],
    rim: 'M32 76 C48 86 68 82 82 64',
    shadow: [50, 92.5, 19, 3.8],
    eye: { cx: 54.0, cy: 49.0, yaw: 0.22, pitch: 0.0, roll: 8.0, scale: 0.82, radius: 29.0 },
  },
  {
    id: 'shield',
    name: '护盾',
    poseLabel: '左转 3/4 守护盾牌',
    note: '左侧宽盾迎光、右侧柔和收敛成厚边',
    path: 'M45.5 11.5 C59.0 11.5 72.0 13.8 79.5 17.5 C84.2 19.8 87.2 23.6 87.2 29.0 V47.0 C87.2 66.2 71.5 79.8 53.0 86.5 C48.8 88.0 44.5 87.8 40.5 86.2 C24.5 79.6 12.2 65.8 12.2 46.5 V26.8 C12.2 21.5 14.5 17.8 18.8 16.0 C25.5 13.2 34.5 11.5 45.5 11.5 Z',
    sideGrad: ['100%', '48%', '58%', '48%', 0.4, 0.08],
    bevel: 'M72 20 V46 C72 62 65 73 56 80',
    grad: [0.32, 0.22, 0.85],
    sheen: [30, 24, 14, 6.0, -14],
    rim: 'M18 68 C30 82 48 86 64 78',
    shadow: [49, 92.5, 20, 3.8],
    eye: { cx: 44.0, cy: 46.5, yaw: -0.2, pitch: 0.0, roll: -2.0, scale: 0.86, radius: 30.0 },
  },
  {
    id: 'cat',
    name: '猫耳',
    poseLabel: '右转 3/4 歪头猫咪',
    note: '左耳舒展右耳微收，安全留白兼容各种挑眉大眼',
    path: 'M52.0 23.0 C57.8 23.0 62.6 23.8 66.8 25.0 C71.6 16.2 77.2 12.0 81.2 13.0 C85.2 14.0 86.8 22.5 85.0 35.4 C87.8 41.4 89.0 47.8 88.8 54.0 C88.2 74.5 72.8 86.5 50.0 86.5 C26.0 86.5 11.2 74.2 11.2 53.5 C11.2 46.8 12.6 40.5 15.2 34.5 C12.8 20.0 14.8 10.6 19.8 9.8 C24.8 9.0 31.2 14.8 36.2 24.4 C41.2 23.4 46.6 23.0 52.0 23.0 Z',
    sideGrad: ['0%', '55%', '45%', '55%', 0.36, 0.06],
    bevel: null,
    grad: [0.4, 0.28, 0.85],
    sheen: [25, 21, 7.5, 4.2, -26],
    rim: 'M23 78 C42 87 64 87 82 76',
    shadow: [50, 92.5, 25, 3.9],
    eye: { cx: 54.8, cy: 54.5, yaw: 0.2, pitch: 0.0, roll: 2.5, scale: 0.86, radius: 31.0 },
  },
  {
    id: 'star',
    name: '星形',
    poseLabel: '左倾 -8° 胖星团',
    note: '柔和右下立体暗影过渡，俏皮歪角胖星团',
    path: 'M38.18 17.23C41.69 12.98 47.51 12.16 52.05 15.28L57.87 19.28C61.69 21.90 67.59 25.04 71.90 26.74L78.46 29.32C83.59 31.34 86.17 36.63 84.60 41.92L82.60 48.68C81.29 53.13 80.13 59.70 79.84 64.33L79.41 71.37C79.07 76.87 74.84 80.96 69.33 81.10L62.28 81.29C57.65 81.41 51.03 82.34 46.54 83.50L39.71 85.27C34.38 86.64 29.18 83.88 27.34 78.69L24.99 72.04C23.44 67.67 20.51 61.67 18.02 57.75L14.23 51.81C11.27 47.16 12.30 41.36 16.67 38.01L22.26 33.72C25.94 30.89 30.74 26.25 33.69 22.67L38.18 17.23Z',
    sideGrad: ['95%', '80%', '52%', '48%', 0.36, 0.08],
    bevel: null,
    grad: [0.36, 0.24, 0.85],
    sheen: [37, 29, 10, 5.0, -32],
    rim: 'M24 76 C44 85 66 84 80 72',
    shadow: [50, 92.0, 23, 3.8],
    eye: { cx: 48.0, cy: 53.5, yaw: -0.16, pitch: 0.0, roll: -6.0, scale: 0.82, radius: 29.0 },
  },
]

export const BOT_EFFECTS: ReadonlyArray<{ id: BotEffectId; name: string }> = [
  { id: 'flat', name: '极简实色' },
  { id: 'volume', name: '钛丝微光' },
]

export const BOT_EYES: ReadonlyArray<{ id: BotEyeId; name: string }> = [
  { id: 'round', name: '圆眼' },
  { id: 'focused', name: '专注' },
  { id: 'curious', name: '好奇' },
  { id: 'sleepy', name: '困倦' },
  { id: 'surprised', name: '惊讶' },
  { id: 'wink', name: '眨眼' },
  { id: 'sideeye', name: '侧目' },
  { id: 'playful', name: '俏皮' },
  { id: 'concerned', name: '担心' },
]

export const BOT_STATES: ReadonlyArray<{ id: BotMotionState; name: string }> = [
  { id: 'idle', name: '空闲' },
  { id: 'working', name: '工作中' },
  { id: 'waiting', name: '等待确认' },
  { id: 'success', name: '完成' },
  { id: 'error', name: '出错' },
  { id: 'paused', name: '暂停' },
]

export function getBotColorName(id: BotColorId): string {
  return translate(`appearance.color.${id}` as MessageKey)
}

export function getBotShapeName(id: BotShapeId): string {
  return translate(`appearance.shape.${id}.name` as MessageKey)
}

export function getBotShapePose(id: BotShapeId): string {
  return translate(`appearance.shape.${id}.pose` as MessageKey)
}

export function getBotShapeNote(id: BotShapeId): string {
  return translate(`appearance.shape.${id}.note` as MessageKey)
}

export function getBotEffectName(id: BotEffectId): string {
  return translate(`appearance.effect.${id}` as MessageKey)
}

export function getBotEyeName(id: BotEyeId): string {
  return translate(`appearance.eye.${id}` as MessageKey)
}

export function getBotMotionStateName(id: BotMotionState): string {
  return translate(`appearance.motion.${id}` as MessageKey)
}
