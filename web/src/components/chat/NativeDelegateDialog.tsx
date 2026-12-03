import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { delegateNativeTask, type Session } from '../../lib/api'
import { useIsRepo } from '../../lib/useIsRepo'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

export default function NativeDelegateDialog({ session, onClose }: { session: Session; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [task, setTask] = useState('')
  const [model, setModel] = useState('')
  const [permissionMode, setPermissionMode] = useState('')
  const [worktree, setWorktree] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const repo = useIsRepo(session.cwd, !session.chatWorkspace)
  const loadModels = useSessionStore((s) => s.loadModels)
  const models = useSessionStore((s) => s.models.native)
  const modelsError = useSessionStore((s) => s.modelsError.native)

  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => { void loadModels('native') }, [loadModels])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (pending || !task.trim()) return
    setPending(true)
    setError('')
    try {
      const child = await delegateNativeTask(session.id, { task, model, permissionMode, worktree })
      const store = useSessionStore.getState()
      await store.loadSessions()
      onClose()
      await store.selectSession(child.id)
    } catch (err) {
      setError(describeError(err))
      setPending(false)
    }
  }

  return createPortal(
    <dialog ref={dialog} className="fork-dialog native-delegate" aria-label="Delegate task"
      onCancel={(event) => { if (pending) event.preventDefault(); else onClose() }}
      onClose={onClose}>
      <form onSubmit={(event) => void submit(event)}>
        <h3>Delegate task</h3>
        <label>Task <textarea className="field" rows={4} value={task} disabled={pending}
          onChange={(event) => setTask(event.target.value)} /></label>
        <label>Model <select className="field" value={model} disabled={pending}
          onChange={(event) => setModel(event.target.value)}>
          <option value="">Parent model</option>
          {models?.map((choice) => <option key={choice.id} value={choice.id}>{choice.name} · {choice.id}</option>)}
        </select></label>
        {modelsError && <p role="status">{modelsError}</p>}
        <label>Permissions <select className="field" value={permissionMode} disabled={pending}
          onChange={(event) => setPermissionMode(event.target.value)}>
          <option value="">Parent permissions</option>
          <option value="read-only">Read only</option>
          {session.permissionMode !== 'read-only' && <option value="auto">Ask before changes</option>}
          {session.permissionMode === 'full-access' && <option value="full-access">Full access</option>}
        </select></label>
        <label className="settings-check"><input type="checkbox" checked={worktree} disabled={pending || repo !== true}
          onChange={(event) => setWorktree(event.target.checked)} /> Create worktree</label>
        {worktree && <p>The subagent starts from the current Git commit in a separate checkout.</p>}
        {error && <p role="alert">{error}</p>}
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" disabled={pending} onClick={onClose}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={pending || !task.trim()}>{pending ? 'Starting…' : 'Start subagent'}</button>
        </div>
      </form>
    </dialog>, document.body,
  )
}
