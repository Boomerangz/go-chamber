import { X } from 'lucide-react'
import { gitReferenceLabel, type GitReferenceSnapshot } from '../../lib/git-references'
import { icon } from '../icon'
import './GitReferenceCards.css'

export default function GitReferenceCards({ items, onRemove, diffs, initiallyOpen = false }: {
  items: GitReferenceSnapshot[]
  onRemove?: (url: string) => void
  initiallyOpen?: boolean
  diffs?: {
    byURL: Record<string, { pending?: boolean; error?: string }>
    include: (item: GitReferenceSnapshot) => Promise<void>
    remove: (url: string) => void
  }
}) {
  return items.map((item) => {
    const label = gitReferenceLabel(item)
    const diff = item.diff
    const pending = diffs?.byURL[item.url]?.pending
    const error = diffs?.byURL[item.url]?.error
    return <div className="git-reference-card" key={item.url}>
      <details open={initiallyOpen || undefined}>
        <summary><span>{label}</span>
          {diff && <small className="git-reference-revision">
            {diff.files.length} {diff.files.length === 1 ? 'file' : 'files'} · {diff.head.slice(0, 12)}
          </small>}
        </summary>
        <div className="git-reference-preview">
          <a href={item.url} target="_blank" rel="noopener noreferrer">View on {item.url.startsWith('https://gitlab.com/') ? 'GitLab' : 'GitHub'}</a>
          {item.body && <p>{item.body}</p>}
          {diff && <details className="git-reference-diff">
            <summary>Show diff</summary>
            {diff.files.length === 0 && <p>This revision has no changed files.</p>}
            {diff.files.map((file) => <pre key={file.path} aria-label={file.path}>{file.diff}</pre>)}
          </details>}
          {diffs && item.kind === 'pull-request' && <div className="git-reference-diff-actions">
            {diff && <button type="button" className="btn btn-xs" onClick={() => diffs.remove(item.url)}>Remove diff</button>}
            {pending && <><span role="status">Loading diff…</span>
              <button type="button" className="btn btn-xs" onClick={() => diffs.remove(item.url)}>Cancel diff</button>
            </>}
            {!diff && !pending && <button type="button" className="btn btn-xs" onClick={() => void diffs.include(item)}>Include diff</button>}
            {error && <p role="alert">{error}</p>}
          </div>}
        </div>
      </details>
      {onRemove && <button type="button" className="btn btn-ghost btn-icon" aria-label={`Remove ${label}`} onClick={() => onRemove(item.url)}>
        <X {...icon(14)} />
      </button>}
    </div>
  })
}
