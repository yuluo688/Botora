import type {
  SkillBinding,
  SkillDraft,
  SkillDraftSummary,
  SkillDraftView,
  SkillExampleResult,
  SkillScanReport,
  SkillTelemetryItem,
  SkillVerifyReport,
  SkillVersion,
} from '@/types'
import { apiRequest } from './client'

function draftPath(id: string): string {
  return `/skill-drafts/${encodeURIComponent(id)}`
}

export function listSkillDrafts(): Promise<SkillDraftSummary[]> {
  return apiRequest('/skill-drafts')
}

export function createSkillDraft(task: string): Promise<SkillDraftView> {
  return apiRequest(`/tasks/${encodeURIComponent(task)}/skill-draft`, 'POST')
}

export function getSkillDraft(id: string): Promise<SkillDraftView> {
  return apiRequest(draftPath(id))
}

export function saveSkillDraft(id: string, draft: Pick<SkillDraft, 'revision' | 'markdown' | 'examples'>): Promise<SkillDraftView> {
  return apiRequest(draftPath(id), 'PUT', draft)
}

export function trialSkillDraft(id: string, revision: number, botId: string, example: number): Promise<SkillExampleResult> {
  return apiRequest(`${draftPath(id)}/trial`, 'POST', { revision, bot_id: botId, example })
}

export function publishSkillDraft(id: string, revision: number, targets: SkillBinding[]): Promise<SkillDraftView> {
  return apiRequest(`${draftPath(id)}/publish`, 'POST', { revision, targets })
}

export function getSkillVersion(id: string, version: number): Promise<SkillVersion> {
  return apiRequest(`${draftPath(id)}/versions/${version}`)
}

export function bindSkillVersion(id: string, botId: string, current: number, version: number): Promise<SkillDraftView> {
  return apiRequest(`${draftPath(id)}/bindings/${encodeURIComponent(botId)}`, 'PUT', { current, version })
}

export function listEvolutionTelemetry(): Promise<{ items: SkillTelemetryItem[] }> {
  return apiRequest('/evolution/telemetry')
}

export function scanSkill(id: string): Promise<SkillScanReport> {
  return apiRequest(`/skills/${encodeURIComponent(id)}/scan`, 'POST', {})
}

export function verifySkill(id: string, botId = '', sampleInput = ''): Promise<SkillVerifyReport> {
  return apiRequest(`/skills/${encodeURIComponent(id)}/verify`, 'POST', { bot_id: botId, sample_input: sampleInput })
}

export function lockSkill(id: string, locked: boolean): Promise<{ skill_id: string; user_locked: boolean }> {
  return apiRequest(`/skills/${encodeURIComponent(id)}/lock`, 'POST', { locked })
}

export function triggerEvolution(botId: string, minCases = 2): Promise<{ evolved: boolean; reason?: string; scan?: SkillScanReport }> {
  return apiRequest('/evolution/evolve', 'POST', { bot_id: botId, min_cases: minCases })
}
