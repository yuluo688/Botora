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
