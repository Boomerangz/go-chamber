import { useEffect, useState } from 'react'
import * as api from '../../lib/api'
import { AgentPageFrame } from './AgentPageFrame'

export function AgentPagesPanel({ sessionId, revision }: { sessionId: string; revision?: number }) {
  const [pages, setPages] = useState<api.AgentPage[]>([])

  useEffect(() => {
    let active = true
    api.listAgentPages(sessionId).then(
      (res) => {
        if (active) setPages(res.pages.filter((p) => !p.waitForResponse))
      },
      () => {},
    )
    return () => {
      active = false
    }
  }, [sessionId, revision])

  if (!pages.length) return null

  return (
    <section className="agent-pages-panel" aria-label="Agent pages">
      {pages.map((p) => (
        <article key={p.id} className="agent-page-card">
          <header className="request-title">
            <span className="request-kw">Page</span> <span>{p.title}</span>
          </header>
          <AgentPageFrame title={p.title} body={p.body} />
        </article>
      ))}
    </section>
  )
}
