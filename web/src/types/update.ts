export type UpdateChannel = 'stable' | 'beta' | (string & {})

export type InstallKind =
  | 'dev'
  | 'windows-installer'
  | 'windows-portable'
  | 'macos-app'
  | 'linux-writable'
  | 'linux-readonly'
  | (string & {})

export type UpdateState =
  | 'idle'
  | 'checking'
  | 'available'
  | 'downloading'
  | 'ready'
  | 'waiting_idle'
  | 'applying'
  | 'failed'

export interface UpdateAsset {
  name: string
  url: string
  size: number
  sha256: string
  kind: string
}

export interface UpdateManifest {
  version: string
  channel: UpdateChannel
  published_at: string
  schema_version: number
  min_schema_version?: number
  release_notes?: string
  release_url?: string
}

export interface UpdatePreferences {
  auto_check: boolean
  auto_download: boolean
  channel: UpdateChannel
  mirror_url: string
}

export interface UpdateBlockers {
  active_tasks: number
  queued_tasks: number
  manual_takeovers: number
  wait_idle_pending: boolean
}

export interface SystemUpdateStatus {
  current_version: string
  commit: string
  schema_version: number
  install_kind: InstallKind
  can_self_update: boolean
  can_self_restart: boolean
  env_reason?: string
  preferences: UpdatePreferences
  state: UpdateState
  progress: number
  downloaded_bytes?: number
  total_bytes?: number
  checked_at?: string
  error?: string
  latest?: UpdateManifest | null
  asset?: UpdateAsset | null
  update_available: boolean
  schema_compatible: boolean
  signature_verified: boolean
  ready_to_install: boolean
  staged_version?: string
  wait_idle_pending?: boolean
  blockers: UpdateBlockers
}

export interface ApplyUpdatePayload {
  force?: boolean
  wait_idle?: boolean
}
