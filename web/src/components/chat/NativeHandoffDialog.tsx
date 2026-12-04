import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { startNativeHandoff, type Item, type Session } from '../../lib/api'
import { useIsRepo } from '../../lib/useIsRepo'
import { saveDraft } from '../../stores/drafts'
import { describeError, notify } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { loadDefaultGoalBudget, parseGoalBudget, saveGoalDraft } from './goalDraft'

export default function NativeHandoffDialog({ session, item, onClose }: {
  session: Session
  item: Item
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [assignment, setAssignment] = useState(item.text ?? '')
  const [goal, setGoal] = useState(false)
  const [budget, setBudget] = useState(loadDefaultGoalBudget)
  const [worktree, setWorktree] = useState(false)
  const [branch, setBranch] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const cwd = session.worktree?.removed ? session.worktree.repo : session.cwd
  const repo = useIsRepo(cwd, !session.chatWorkspace)
  const heading = item.kind === 'plan' ? 'Start new session from this plan' : 'Start new session from this answer'
  const goalBudget = goal ? parseGoalBudget(budget) : 0
  const longGoal = goal && new TextEncoder().encode(assignment.trim()).length > 5000
  const valid = !!assignment.trim() && goalBudget !== undefined && !longGoal
  useEffect(() => { dialog.current?.showModal() }, [])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (pending || !valid) return
    setPending(true)
    setError('')
    try {
      const result = await startNativeHandoff(session.id, item.id, {
        assignment, goal, tokenBudget: goalBudget, worktree: worktree && repo === true, branch,
      })
      if (result.startError) {
        if (result.draft) saveDraft(result.session.id, result.draft)
        if (goal) saveGoalDraft(result.session.id, budget)
        notify({ kind: 'error', text: result.startError, sessionId: result.session.id })
      }
      const store = useSessionStore.getState()
      await store.loadSessions()
      await store.selectSession(result.session.id)
      onClose()
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }
  return createPortal(
    <dialog ref={dialog} className="fork-dialog native-handoff" aria-label={heading}
      onCancel={(event) => { if (pending) event.preventDefault() }}
      onClose={onClose}>
      <form onSubmit={(event) => void submit(event)}>
        <h3>{heading}</h3>
        <label>Assignment <textarea className="field" rows={5} value={assignment}
          disabled={pending} onChange={(event) => setAssignment(event.target.value)} /></label>
        <label className="settings-check"><input type="checkbox" checked={goal} disabled={pending}
          onChange={(event) => setGoal(event.target.checked)} /> Run as goal</label>
        {goal && <label>Goal token budget <input className="field" inputMode="numeric" value={budget}
          placeholder="No limit" disabled={pending} onChange={(event) => setBudget(event.target.value)} /></label>}
        {longGoal && <p role="alert">Shorten the assignment to fit the goal limit of 5,000 bytes.</p>}
        {goalBudget === undefined && <p role="alert">Enter a whole number of tokens or leave the budget blank.</p>}
        <label className="settings-check"><input type="checkbox" checked={worktree && repo === true}
          disabled={pending || repo !== true} onChange={(event) => setWorktree(event.target.checked)} /> Create worktree</label>
        {worktree && repo === true ? <label>Worktree branch
          <input className="field" value={branch} placeholder="Generate a name" disabled={pending}
            onChange={(event) => setBranch(event.target.value)} />
        </label> : <p>Folder <span className="mono">{cwd}</span></p>}
        {error && <p role="alert">{error}</p>}
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" disabled={pending} onClick={() => dialog.current?.close()}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={pending || !valid}>{pending ? 'Starting…' : 'Start session'}</button>
        </div>
      </form>
    </dialog>, document.body,
  )
}
