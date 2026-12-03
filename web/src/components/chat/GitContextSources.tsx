import { useEffect, useState } from 'react'
import { gitContextSources, type GitContextSource } from '../../lib/api'
import { gitReferenceLabel } from '../../lib/git-references'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

export default function GitContextSources({ sessionId }: { sessionId: string }) {
  const latest = useSessionStore(({ activeId, chat }) => activeId === sessionId ? chat.order.findLast((id) => {
    const item = chat.items[id]
    return item?.kind === 'user_message' && item.status === 'completed' && !item.parentItemId
  }) : undefined)
  const [revision, setRevision] = useState(0)
  const [result, setResult] = useState<{ sources?: GitContextSource[]; error?: string; latest?: string; revision: number }>()
  const loading = !result || result.latest !== latest || result.revision !== revision

  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    void gitContextSources(sessionId, signal).then((sources) => {
      if (!signal.aborted) setResult({ sources, latest, revision })
    }, (error: unknown) => {
      if (!signal.aborted) setResult((current) => ({ sources: current?.sources, error: describeError(error), latest, revision }))
    })
    return () => controller.abort()
  }, [sessionId, latest, revision])

  return <section className="git-context-sources" aria-label="Context sources" aria-busy={loading || undefined}>
    <h3>Context sources</h3>
    {loading && !result?.sources && <p role="status">Loading Git references…</p>}
    {!loading && result?.error && <p role="alert">{result.error}{' '}
      <button type="button" className="btn btn-xs" onClick={() => setRevision((current) => current + 1)}>Retry</button>
    </p>}
    {!loading && !result?.error && result?.sources?.length === 0 && <p>Git references from sent messages appear here.</p>}
    {result?.sources?.length ? <ul>
      {result.sources.map((source) => <li key={source.url}>
        <a href={source.url} target="_blank" rel="noopener noreferrer">
          {gitReferenceLabel({ ...source, title: source.title || source.repository })}
        </a>
        <small>{source.repository} · {source.host === 'github.com' ? 'GitHub' : 'GitLab'}{source.state && ` · ${source.state}`}</small>
        {source.diffHead && <small>Attached diff <code title={source.diffHead}>{source.diffHead.slice(0, 12)}</code></small>}
      </li>)}
    </ul> : null}
  </section>
}
