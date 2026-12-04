export interface SkillDraftSummary {
  task_id: string
  bot_id: string
  name: string
  revision: number
  latest_version: number
  published_revision: number
  updated_at: string
}

export interface SkillExample {
  name: string
  input: string
  expected: string
}

export interface SkillDraft extends SkillDraftSummary {
  markdown: string
  examples: SkillExample[]
  bindings: Record<string, number>
}

export interface SkillVersionSummary {
  version: number
  name: string
  published_at: string
}

export interface SkillVersion extends SkillVersionSummary {
  task_id: string
  markdown: string
  examples: SkillExample[]
}

export interface SkillDraftView {
  draft: SkillDraft
  versions: SkillVersionSummary[]
  diff: string
}

export interface SkillBinding {
  bot_id: string
  version: number
}

export interface SkillExampleResult {
  output: string
  expected: string
}

export interface SkillTelemetryItem {
  skill_id: string
  bot_id?: string
  uses: number
  successes: number
  failures: number
  corrections: number
  confidence: number
  lifecycle_state: 'draft' | 'probation' | 'active' | 'cold' | 'archived'
  user_locked: boolean
  provenance: string
  last_scan_status: string
  last_verified_at: number
  last_verify_ok: boolean
  last_used_at: number
  updated_at: number
}

export interface SkillScanReport {
  safe: boolean
  risk_score: number
  findings?: Array<{ severity: string; rule: string; detail: string }>
}

export interface SkillVerifyReport {
  skill_id: string
  ok: boolean
  sample_executed: boolean
  output: string
  tool_calls: number
  checks_passed: number
  checks_total: number
  scan: SkillScanReport
  duration_ms: number
}
