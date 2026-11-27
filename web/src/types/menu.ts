export type IconName =
  | 'plus'
  | 'bot'
  | 'browser'
  | 'chat'
  | 'repeat'
  | 'routines'
  | 'pin'
  | 'edit'
  | 'rename'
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
  | 'chevronRight'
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
  | 'grid'
  | 'list'
  | 'down'
  | 'download'
  | 'upload'
  | 'attachment'
  | 'paperclip'
  | 'refresh'
  | 'rotate'
  | 'hand'
  | 'globe'
  | 'info'
  | 'check'
  | 'lock'
  | 'keyboard'
  | 'play'
  | 'pointer'
  | 'sliders'
  | 'close'
  | 'logout'
  | 'settings'
  | 'image'
  | 'stop'
  | 'users'
  | 'at'
  | 'chevron-up'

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
