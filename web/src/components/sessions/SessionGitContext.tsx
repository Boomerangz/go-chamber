import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Link2, X } from 'lucide-react'
import type { Session } from '../../lib/api'
import { sessionTitle } from '../../lib/sessions'
import GitContextSources from '../chat/GitContextSources'
import { icon } from '../icon'
import './SessionGitContext.css'

export default function SessionGitContext({ session }: { session: Session }) {
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  const label = `Linked Git items for ${sessionTitle(session)}`
  useEffect(() => {
    if (open) dialog.current?.showModal()
  }, [open])
  const close = () => {
    setOpen(false)
    requestAnimationFrame(() => trigger.current?.focus())
  }

  return <>
    <button ref={trigger} type="button" className="btn btn-ghost btn-icon session-git-context"
      aria-label={label} title="Linked Git items" aria-haspopup="dialog" aria-expanded={open}
      onClick={() => setOpen(true)}>
      <Link2 {...icon(15)} />
    </button>
    {open && createPortal(<dialog className="fork-dialog session-git-context-dialog" ref={dialog} aria-label={label}
      onCancel={(event) => { event.preventDefault(); close() }}>
      <header>
        <h3>{sessionTitle(session)}</h3>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Close linked Git items" onClick={close}>
          <X {...icon(16)} />
        </button>
      </header>
      <GitContextSources sessionId={session.id} />
    </dialog>, document.body)}
  </>
}
