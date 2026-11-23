export type BotColorId =
  | 'blue'
  | 'red'
  | 'orange'
  | 'yellow'
  | 'lime'
  | 'mint'
  | 'teal'
  | 'indigo'
  | 'purple'
  | 'pink'

export type BotShapeId = 'square' | 'round' | 'capsule' | 'triangle' | 'hexagon' | 'flower'

export type BotEffectId = 'flat' | 'volume'

export type BotEyeId =
  | 'natural'
  | 'round'
  | 'bean'
  | 'slim'
  | 'dot'
  | 'focused'
  | 'curious'
  | 'happy'
  | 'sleepy'
  | 'surprised'
  | 'wink'
  | 'sideeye'
  | 'sparkle'
  | 'playful'
  | 'calm'
  | 'concerned'

export type BotMotionState = 'idle' | 'working' | 'waiting' | 'success' | 'error' | 'paused'

export interface BotAppearance {
  color: BotColorId
  shape: BotShapeId
  style: BotEffectId
  eyes: BotEyeId
  followState?: boolean
}

export interface NormalizedBotAppearance {
  color: BotColorId
  shape: BotShapeId
  style: BotEffectId
  eyes: BotEyeId
  followState: boolean
}
