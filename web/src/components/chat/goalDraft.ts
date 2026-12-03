const key = 'gc.goal-draft:'
const defaultKey = 'gc.goal-budget'

export function parseGoalBudget(value: string): number | undefined {
  if (!/^\d*$/.test(value)) return undefined
  const budget = Number(value)
  return Number.isSafeInteger(budget) ? budget : undefined
}

export function loadGoalDraft(id: string): string | null {
  try { return sessionStorage.getItem(key + id) } catch { return null }
}

export function saveGoalDraft(id: string, draft: string | null) {
  try {
    if (draft === null) sessionStorage.removeItem(key + id)
    else sessionStorage.setItem(key + id, draft)
  } catch {
    // The composer still keeps the goal draft in memory.
  }
}

export function loadDefaultGoalBudget(): string {
  try {
    const budget = localStorage.getItem(defaultKey) ?? ''
    return parseGoalBudget(budget) === undefined ? '' : budget
  } catch { return '' }
}

export function saveDefaultGoalBudget(budget: string) {
  if (parseGoalBudget(budget) === undefined) return
  try { localStorage.setItem(defaultKey, budget) } catch {
    // A browser without storage can set a budget for each goal.
  }
}
