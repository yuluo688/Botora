import type { Task } from './task'

export interface WorkspacePage {
  id: string
  title: string
  url?: string
  read_only: boolean
  interactive_web?: boolean
  shared_browser?: boolean
  host_desktop?: boolean
}

export interface WorkspaceRestore {
  revision: string
  origins: string[]
  selected: number
  omitted: number
}

export interface Workspace {
  task?: Task
  pages: WorkspacePage[]
  selected_page?: string
  can_takeover: boolean
  can_release: boolean
  saved_revision?: string
  saved_state?: string
  restore_candidates?: WorkspaceRestore
}

export interface WorkspaceFileEntry {
  name: string
  path: string
  directory: boolean
  size?: number
  updated_at?: string
}

export interface UnifiedFileItem {
  id: string
  name: string
  path?: string
  size: number
  content_type?: string
  kind: 'image' | 'video' | 'file' | (string & {})
  width?: number
  height?: number
  created_at?: string
  preview_url?: string
  download_url: string
}

export interface WorkspaceTextFile {
  content: string
  version: string
}

export interface WorkspaceDraft {
  path: string
  folder: string
  text: string
  original: string
  version: string
  name: string
}
