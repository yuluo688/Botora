export type IconName =
  | 'plus'
  | 'bot'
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
  | 'refresh'
  | 'rotate'
  | 'hand'
  | 'globe'
  | 'info'
  | 'check'
  | 'lock'
  | 'keyboard'
  | 'play'
  | 'sliders'
  | 'close'
  | 'logout'
  | 'settings'
  | 'image'
  | 'stop'
  | 'users'
  | 'at'
  | 'drag'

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

export interface MenuAnchorRect {
  left: number
  top: number
  right: number
  bottom: number
  width: number
  height: number
}

export interface ContextMenuState<T = unknown> {
  x: number
  y: number
  items: ContextMenuItem[]
  title: string
  data: T
  anchor?: MenuAnchorRect
  anchorKey?: string
  popover?: boolean
}
