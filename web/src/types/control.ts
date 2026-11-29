import type { WorkspacePage } from './workspace'

export interface WebDialogState {
  url: string
  dialog?: 'alert' | 'confirm' | 'prompt' | (string & {})
  message?: string
}

export interface ControlFrame {
  frame_id: number
  navigation: number
  viewport: number
  target_id: string
  width: number
  height: number
  css_width: number
  css_height: number
  jpeg: string
}

export interface ControlAckPacket {
  ack: number
  notice?: string
  selected_page?: string
  public_frame?: boolean
  interactive_web?: boolean
  host_desktop?: boolean
  host_os?: string
}

export interface ControlWebPacket {
  web: WebDialogState
}

export interface ControlPagesPacket {
  workspace_pages: WorkspacePage[]
}

export type ControlPacket = ControlFrame | ControlAckPacket | ControlWebPacket | ControlPagesPacket

export interface ControlGesture {
  id: number
  x: number
  y: number
  moved: boolean
  scroll: boolean
  button?: 'left' | 'right' | 'middle'
}
