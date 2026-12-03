import type { AutoReviewStatus } from './api'

export const autoReviewLabels: Record<AutoReviewStatus, string> = {
  reviewing: 'Auto-review is reviewing changes',
  implementing: 'Auto-review is addressing findings',
  approved: 'Auto-review approved',
  disputed: 'Auto-review disputed',
  'limit-reached': 'Auto-review reached the round limit',
  stopped: 'Auto-review stopped',
  failed: 'Auto-review failed',
  interrupted: 'Auto-review interrupted by a server restart',
}

export function autoReviewRunning(status?: AutoReviewStatus): boolean {
  return status === 'reviewing' || status === 'implementing'
}
