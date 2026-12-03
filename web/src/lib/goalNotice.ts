import type { SessionGoal, TurnResult } from './api'

const titles: Partial<Record<SessionGoal['status'], string>> = {
  complete: 'Goal complete',
  blocked: 'Goal blocked',
  budgetLimited: 'Goal budget reached',
  usageLimited: 'Goal usage limit reached',
}

export function goalNotice(result?: TurnResult): { title: string; text: string } | null {
  if (!result || result.stopped || result.isError || result.interruptionReason) return null
  const goal = result.goal
  if (!goal?.status) return null
  const title = titles[goal.status]
  return title ? { title, text: goal.note?.trim() || goal.objective?.trim() || '' } : null
}
