export type IconName =
  | 'plus'
  | 'bot'
  | 'chat'
  | 'repeat'
  | 'pin'
  | 'edit'
  | 'trash'
  | 'copy'
  | 'reply'
  | 'file'
  | 'sparkle'
  | 'expand'
  | 'chevron-down'
  | 'more'
  | 'search'
  | 'screen'
  | 'folder'
  | 'clock'
  | 'send'
  | 'back'
  | 'panel'
  | 'list'
  | 'down'
  | 'logo'
  | 'sliders'
  | 'close'
  | 'logout'
  | 'settings'

export interface MenuActionItem {
  id: string
  label: string
  icon: IconName
  danger?: boolean
  disabled?: boolean
  hint?: string
  separator?: false
}

export interface MenuSeparatorItem {
  separator: true
}

export type ContextMenuItem = MenuActionItem | MenuSeparatorItem

export interface ContextMenuState<T = unknown> {
  x: number
  y: number
  items: ContextMenuItem[]
  title: string
  data: T
}
