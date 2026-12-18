import { useEffect, useRef } from 'react'
import { Plus } from 'lucide-react'
import { icon } from '../icon'
import { openProjectSessionDraft } from '../shell/overlay'
import { matches } from '../chat/useMedia'
import ArchivedSessions from './ArchivedSessions'
import HistoryPanel from './HistoryPanel'
import { useListAnchor } from './useListAnchor'
import SessionList from './SessionList'
import { useSessionStore } from '../../stores/session'
import './Sidebar.css'

export default function Sidebar() {
  // A new search reads from the top: what matches is above, not scrolled past.
  const body = useRef<HTMLDivElement>(null)
  const query = useSessionStore((s) => s.query)
  const searched = useRef(query)
  // Rows in sight stay in place while the list changes around them.
  useListAnchor(body)
  useEffect(() => {
    if (searched.current === query) return
    searched.current = query
    if (body.current) body.current.scrollTop = 0
  }, [query])
  return (
    <aside className="sidebar panel" aria-labelledby="sidebar-heading">
      <h2 id="sidebar-heading" className="sr-only">
        Sessions
      </h2>
      <div className="sidebar-body" ref={body} onMouseDown={(event) => {
        // On narrow screens, blurring search restores the pane bar and can
        // move a result between mouse down and up. Let its click open the chat first.
        if (event.button === 0 && matches('(max-width: 720px)') &&
          document.activeElement?.matches('.session-search input') &&
          event.target instanceof Element && event.target.closest('button.session')) {
          event.preventDefault()
        }
      }}>
        <SessionList
          onCreateIn={openProjectSessionDraft}
          headerAction={
            <button
              type="button"
              className="btn new-session-open"
              aria-label="New session…"
              title="New session (n)"
              aria-haspopup="dialog"
              onClick={() => openProjectSessionDraft()}
            >
              <Plus {...icon(15)} />
              <span className="new-session-label">New</span>
            </button>
          }
        />
        <ArchivedSessions />
        <HistoryPanel />
      </div>
    </aside>
  )
}
