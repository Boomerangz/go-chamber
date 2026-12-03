import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { startNativeReview, type ChangeScope, type PullRequestPreview, type Session } from '../../lib/api'
import { changeScopeLabels } from '../../lib/walkthroughExport'
import { saveDraft } from '../../stores/drafts'
import { describeError, notify } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

export default function NativeReviewDialog({ session, scope, pullRequest, viaHandoff = false, onStarted, onClose }: {
  session: Session
  scope: ChangeScope
  pullRequest?: PullRequestPreview
  viaHandoff?: boolean
  onStarted?: () => void
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const request = useRef<AbortController>(null)
  const [selectedScope, setSelectedScope] = useState(scope)
  const [model, setModel] = useState('')
  const [focus, setFocus] = useState('')
  const [handoff, setHandoff] = useState(viaHandoff && !!session.nativeId)
  const [auto, setAuto] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const models = useSessionStore((s) => s.models.native)
  const modelsError = useSessionStore((s) => s.modelsError.native)
  const loadModels = useSessionStore((s) => s.loadModels)
  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => { void loadModels('native', session.cwd) }, [loadModels, session.cwd])
  useEffect(() => () => request.current?.abort(), [])

  const cancel = () => {
    if (pending && !handoff) return
    request.current?.abort()
    onClose()
  }

  const start = async (event: FormEvent) => {
    event.preventDefault()
    if (pending) return
    const controller = new AbortController()
    request.current = controller
    setPending(true)
    setError('')
    try {
      const selection = pullRequest && { url: pullRequest.url, snapshot: pullRequest.snapshot }
      const result = await startNativeReview(session.id, { scope: selectedScope, model, focus, handoff, auto, pullRequest: selection }, controller.signal)
      if (controller.signal.aborted) return
      onStarted?.()
      if (result.draft) saveDraft(result.session.id, result.draft)
      if (result.startError) notify({ kind: 'error', text: result.startError, sessionId: result.session.id })
      const store = useSessionStore.getState()
      await store.loadSessions()
      await store.selectSession(result.session.id)
      onClose()
    } catch (err) {
      if (!controller.signal.aborted) setError(describeError(err))
    } finally {
      if (!controller.signal.aborted) setPending(false)
    }
  }

  return createPortal(
    <dialog ref={dialog} className="fork-dialog" aria-label="Review changes"
      onCancel={(event) => { event.preventDefault(); cancel() }} onClose={onClose}>
      <form onSubmit={(event) => void start(event)}>
        <h3>Review changes</h3>
        <p>New read-only session</p>
        {pullRequest ? <p>{pullRequest.repository} #{pullRequest.number} · <code title={pullRequest.head}>{pullRequest.head.slice(0, 12)}</code></p> : <label>Review scope
          <select className="field" value={selectedScope} disabled={pending}
            onChange={(event) => setSelectedScope(event.target.value as ChangeScope)}>
            {session.worktree && <option value="">{changeScopeLabels['']}</option>}
            {(['uncommitted', 'staged', 'unstaged', 'branch'] as const).map((choice) => (
              <option key={choice} value={choice}>{changeScopeLabels[choice]}</option>
            ))}
          </select>
        </label>}
        <label>Review model
          <select className="field" value={model} disabled={pending} onChange={(event) => setModel(event.target.value)}>
            <option value="">{session.model ? 'Current session model' : 'Default Native model'}</option>
            {models?.map((choice) => <option key={choice.id} value={choice.id}>{choice.name} · {choice.id}</option>)}
          </select>
        </label>
        {modelsError && <p role="status">{modelsError}</p>}
        <label>Review focus
          <textarea className="field" rows={3} placeholder="Optional" value={focus} disabled={pending}
            onChange={(event) => setFocus(event.target.value)} />
        </label>
        <label className="settings-check">
          <input type="checkbox" checked={handoff} disabled={pending || !session.nativeId}
            onChange={(event) => setHandoff(event.target.checked)} /> Generate handoff from implementation chat
        </label>
        {!pullRequest && <label className="settings-check">
          <input type="checkbox" checked={auto} disabled={pending || session.permissionMode === 'read-only'}
            onChange={(event) => setAuto(event.target.checked)} /> Run auto-review
        </label>}
        {auto && <p>Send findings back for fixes and review again for up to five rounds. The implementation session keeps its permissions.</p>}
        {pending && handoff && <p role="status">Preparing a handoff in the implementation chat…</p>}
        {error && <p role="alert">{error}</p>}
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" disabled={pending && !handoff} onClick={cancel}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={pending}>{pending ? 'Starting…' : 'Start review'}</button>
        </div>
      </form>
    </dialog>, document.body,
  )
}
