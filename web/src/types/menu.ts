export type IconName =
  | 'plus'
  | 'bot'
  | 'brand-face'
  | 'chat'
  | 'repeat'
  | 'routines'
  | 'pin'
  | 'edit'
  | 'rename'
  | 'trash'
  | 'delete'
  | 'copy'
  | 'reply'
  | 'quote'
  | 'markdown'
  | 'retry'
  | 'file'
  | 'sparkle'
  | 'expand'
  | 'external'
  | 'chevron-down'
  | 'chevron'
  | 'left'
  | 'more'
  | 'search'
  | 'screen'
  | 'folder'
  | 'workspace'
  | 'clock'
  | 'send'
  | 'arrow'
  | 'arrowRight'
  | 'back'
  | 'panel'
  | 'list'
  | 'down'
  | 'download'
  | 'upload'
  | 'refresh'
  | 'rotate'
  | 'hand'
  | 'globe'
  | 'info'
  | 'check'
  | 'lock'
  | 'wifi'
  | 'keyboard'
  | 'play'
  | 'pointer'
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
