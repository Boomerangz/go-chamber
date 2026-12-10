import { useEffect, useRef } from 'react'
import { X } from 'lucide-react'
import { useLayoutStore } from '../../stores/layout'
import { useSessionStore } from '../../stores/session'
import { icon } from '../icon'
import { replacingHistory } from '../shell/routeSync'
import RequestTray from './RequestTray'

export default function RequestsDialog({ onClose }: { onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    if (dialog.current && !dialog.current.open) dialog.current.showModal()
  }, [])

  const openSession = (id: string) => {
    const { mode, setMode } = useLayoutStore.getState()
    const select = () => { void useSessionStore.getState().selectSession(id) }
    if (mode === 'agents') select()
    else {
      // Stage the session in the current section, then navigate in one Back step.
      replacingHistory(select)
      setMode('agents')
    }
    onClose()
  }

  return (
    <dialog className="settings requests-dialog" aria-label="Requests" ref={dialog} onCancel={onClose} onClose={onClose}>
      <header className="shortcut-head">
        <h2>Requests</h2>
        <button type="button" className="btn btn-ghost btn-icon" aria-label="Close requests" onClick={onClose} autoFocus>
          <X {...icon(16)} />
        </button>
      </header>
      <RequestTray onOpenSession={openSession} />
    </dialog>
  )
}
