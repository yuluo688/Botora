export type BotColorId =
  | 'blue'
  | 'sky'
  | 'teal'
  | 'mint'
  | 'lime'
  | 'yellow'
  | 'orange'
  | 'red'
  | 'pink'
  | 'navy'
  | 'indigo'
  | 'purple'
  | 'lavender'
  | 'blush'
  | 'crimson'
  | 'caramel'
  | 'sand'
  | 'silver'

export type BotShapeId =
  | 'square'
  | 'round'
  | 'capsule'
  | 'triangle'
  | 'hexagon'
  | 'flower'
  | 'droplet'
  | 'cloud'
  | 'diamond'
  | 'shield'
  | 'cat'
  | 'star'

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
