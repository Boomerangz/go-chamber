import type { GitBoardChecks as Checks } from '../../lib/api'

const labels: Record<string, string> = {
  success: 'Passed', failure: 'Failed', pending: 'Pending', running: 'Running',
  canceled: 'Canceled', 'action-required': 'Action required', skipped: 'Skipped',
  neutral: 'Neutral', stale: 'Stale',
}

function CheckStatus({ status }: { status: string }) {
  return <span className="git-board-check-status" data-status={status}>{labels[status] ?? 'Unknown'}</span>
}

export default function GitBoardChecks({ checks, refreshing, refresh }: { checks: Checks; refreshing: boolean; refresh: () => void }) {
  return <section className="git-board-checks" aria-label="Checks" aria-busy={refreshing}>
    <header>
      <h3>Checks</h3>
      {checks.status && <CheckStatus status={checks.status} />}
      {checks.url && <a href={checks.url} target="_blank" rel="noopener noreferrer">View pipeline</a>}
      <button type="button" className="btn btn-xs" disabled={refreshing} onClick={refresh}>Refresh checks</button>
    </header>
    {checks.unavailable && <p role="status">Checks are unavailable for this revision.</p>}
    {checks.incomplete && <p role="status">Some checks aren’t shown. Open the pull request on the host for the full list.</p>}
    {!!checks.items.length && <ul aria-label="Check results">
      {checks.items.map((check, index) => <li key={`${index}:${check.name}`}>
        {check.url ? <a href={check.url} target="_blank" rel="noopener noreferrer">{check.name}</a> : <span>{check.name}</span>}
        <CheckStatus status={check.status} />
      </li>)}
    </ul>}
    {!checks.unavailable && !checks.incomplete && !checks.status && checks.items.length === 0 && <p>No checks reported.</p>}
  </section>
}
