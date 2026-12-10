import type { QuotaSnapshot, QuotaWindow } from '../../lib/api'
import { hasReset, resetLabel } from '../../lib/format'

export function agentQuotaWarning(snapshot: QuotaSnapshot, now: Date): { text: string; blocked: boolean } | null {
  const exhausted = (window: QuotaWindow) => window.status === 'rejected' || window.usedPct >= 100
  const windows = snapshot.windows ?? []
  const current = windows.filter((window) => !hasReset(window.resetsAt, now))
  const exhaustedNow = current.filter(exhausted)
  const reachedWithoutWindow = snapshot.reached && !windows.some(exhausted) &&
    (current.length > 0 || windows.length === 0)
  const blocked = exhaustedNow.length > 0 || Boolean(reachedWithoutWindow)
  if (blocked) {
    const limits = exhaustedNow.length > 0 ? exhaustedNow : current
    const reset = limits.some((window) => !window.resetsAt) ? undefined : limits
      .map((window) => window.resetsAt)
      .sort()
      .at(-1)
    const when = resetLabel(reset, now)
    return { text: when ? `usage limit reached · ${when}` : 'usage limit reached', blocked }
  }
  const max = Math.max(0, ...current.map((window) => window.usedPct))
  return max >= 90 ? { text: `${Math.min(99, Math.round(max))}% of usage limit`, blocked } : null
}
