import type {
  BotColorId,
  BotEffectId,
  BotEyeId,
  BotMotionState,
  BotShapeId,
} from '@/types'

export const BOT_COLORS: ReadonlyArray<{ id: BotColorId; name: string; hex: string }> = [
  { id: 'blue', name: '蓝色', hex: '#369CE8' },
  { id: 'red', name: '珊瑚红', hex: '#EF665C' },
  { id: 'orange', name: '橙色', hex: '#E8A349' },
  { id: 'yellow', name: '黄色', hex: '#E8C65B' },
  { id: 'lime', name: '草绿', hex: '#9EC650' },
  { id: 'mint', name: '薄荷绿', hex: '#60B79B' },
  { id: 'teal', name: '青色', hex: '#40B5BA' },
  { id: 'indigo', name: '靛蓝', hex: '#7A85E8' },
  { id: 'purple', name: '紫色', hex: '#B183E8' },
  { id: 'pink', name: '粉色', hex: '#DA7BAE' },
]

export const BOT_SHAPES: ReadonlyArray<{ id: BotShapeId; name: string; path: string; eyeY: number }> = [
  {
    id: 'square',
    name: '方形',
    path: 'M30 12C17 12 12 20 12 35L13 68C14 82 21 87 36 87L68 86C82 85 88 78 88 63L87 32C86 17 78 11 63 11Z',
    eyeY: 43,
  },
  {
    id: 'round',
    name: '圆形',
    path: 'M50 10C27 10 10 27 10 51C10 76 27 88 50 88C74 88 90 73 90 50C90 27 74 10 50 10Z',
    eyeY: 43,
  },
  {
    id: 'capsule',
    name: '胶囊',
    path: 'M34 23C17 23 9 34 9 52C9 70 20 81 37 81H65C83 81 91 70 91 52C91 34 81 23 64 23Z',
    eyeY: 45,
  },
  {
    id: 'triangle',
    name: '三角',
    path: 'M42 16C47 7 55 8 60 17L88 67C95 80 87 88 74 88H26C12 88 7 79 14 66Z',
    eyeY: 52,
  },
  {
    id: 'hexagon',
    name: '六边',
    path: 'M34 12C31 12 28 14 26 18L10 44C7 48 7 53 10 57L27 83C29 87 33 89 38 89H63C68 89 71 87 74 83L90 57C93 53 93 48 90 44L74 18C71 14 68 12 64 12Z',
    eyeY: 43,
  },
  {
    id: 'flower',
    name: '花形',
    path: 'M50 17C62 3 76 12 76 26C95 25 99 43 87 53C99 68 87 84 73 80C68 97 49 98 42 84C24 94 11 81 18 65C0 59 5 39 20 35C17 18 37 7 50 17Z',
    eyeY: 45,
  },
]

export const BOT_EFFECTS: ReadonlyArray<{ id: BotEffectId; name: string }> = [
  { id: 'flat', name: '平面' },
  { id: 'volume', name: '立体' },
]

export const BOT_EYES: ReadonlyArray<{ id: BotEyeId; name: string }> = [
  { id: 'natural', name: '自然' },
  { id: 'round', name: '圆眼' },
  { id: 'bean', name: '豆豆' },
  { id: 'slim', name: '细长' },
  { id: 'dot', name: '点点' },
  { id: 'focused', name: '专注' },
  { id: 'curious', name: '好奇' },
  { id: 'happy', name: '开心' },
  { id: 'sleepy', name: '困倦' },
  { id: 'surprised', name: '惊讶' },
  { id: 'wink', name: '眨眼' },
  { id: 'sideeye', name: '侧目' },
  { id: 'sparkle', name: '星星' },
  { id: 'playful', name: '俏皮' },
  { id: 'calm', name: '平静' },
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
