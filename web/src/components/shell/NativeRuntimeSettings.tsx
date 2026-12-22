import { useEffect, useId, useState, type FormEvent } from 'react'
import { getNativeRuntimeSettings, saveNativeRuntimeSettings } from '../../lib/api'
import { describeError } from '../../stores/notices'

export default function NativeRuntimeSettings() {
  const hint = useId()
  const [saved, setSaved] = useState<{ turnStepLimit: number; persistentShell: boolean; retryMaxAttempts: number; goalMaxAutoTurns: number }>()
  const [draft, setDraft] = useState('')
  const [retryDraft, setRetryDraft] = useState('3')
  const [goalTurnsDraft, setGoalTurnsDraft] = useState('20')
  const [persistentShell, setPersistentShell] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [confirmed, setConfirmed] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    void getNativeRuntimeSettings(controller.signal).then(({ turnStepLimit, persistentShell: ps, retryMaxAttempts, goalMaxAutoTurns }) => {
      if (controller.signal.aborted) return
      const nextPs = Boolean(ps)
      const nextRetry = retryMaxAttempts ?? 3
      const nextGoalTurns = goalMaxAutoTurns ?? 20
      setSaved({ turnStepLimit, persistentShell: nextPs, retryMaxAttempts: nextRetry, goalMaxAutoTurns: nextGoalTurns })
      setDraft(String(turnStepLimit))
      setRetryDraft(String(nextRetry))
      setGoalTurnsDraft(String(nextGoalTurns))
      setPersistentShell(nextPs)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
  }, [])

  const limit = Number(draft)
  const retry = Number(retryDraft)
  const goalTurns = Number(goalTurnsDraft)
  const changed = saved !== undefined && (
    limit !== saved.turnStepLimit ||
    persistentShell !== saved.persistentShell ||
    retry !== saved.retryMaxAttempts ||
    goalTurns !== saved.goalMaxAutoTurns
  )
  const canSave = changed && !pending &&
    Number.isInteger(limit) && limit >= 1 && limit <= 1000 &&
    Number.isInteger(retry) && retry >= 1 && retry <= 5 &&
    Number.isInteger(goalTurns) && goalTurns >= 1 && goalTurns <= 200
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!canSave) return
    setPending(true)
    setError('')
    try {
      const payload: { turnStepLimit: number; persistentShell: boolean; retryMaxAttempts?: number; goalMaxAutoTurns?: number } = {
        turnStepLimit: limit,
        persistentShell,
      }
      if (retry !== saved.retryMaxAttempts) {
        payload.retryMaxAttempts = retry
      }
      if (goalTurns !== saved.goalMaxAutoTurns) {
        payload.goalMaxAutoTurns = goalTurns
      }
      const { turnStepLimit, persistentShell: ps, retryMaxAttempts, goalMaxAutoTurns } = await saveNativeRuntimeSettings(payload)
      const nextPs = Boolean(ps)
      const nextRetry = retryMaxAttempts ?? retry
      const nextGoalTurns = goalMaxAutoTurns ?? goalTurns
      setSaved({ turnStepLimit, persistentShell: nextPs, retryMaxAttempts: nextRetry, goalMaxAutoTurns: nextGoalTurns })
      setDraft(String(turnStepLimit))
      setRetryDraft(String(nextRetry))
      setGoalTurnsDraft(String(nextGoalTurns))
      setPersistentShell(nextPs)
      setConfirmed(true)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  return <section aria-label="Native turn limits" data-setting="turn-limit" tabIndex={-1}>
    <form className="chat-defaults-form" onSubmit={(event) => void submit(event)}>
      <label className="settings-row">
        <span className="settings-label">Maximum steps per turn</span>
        <input className="field field-sm" type="number" min={1} max={1000} step={1} required
          aria-describedby={hint} value={draft} disabled={saved === undefined || pending} onChange={(event) => {
            setDraft(event.target.value)
            setError('')
            setConfirmed(false)
          }} />
      </label>
      <label className="settings-row">
        <span className="settings-label">Max attempts per model request</span>
        <input className="field field-sm" type="number" min={1} max={5} step={1} required
          value={retryDraft} disabled={saved === undefined || pending} onChange={(event) => {
            setRetryDraft(event.target.value)
            setError('')
            setConfirmed(false)
          }} />
      </label>
      <label className="settings-row">
        <span className="settings-label">Goal max continuations</span>
        <input className="field field-sm" type="number" min={1} max={200} step={1} required
          value={goalTurnsDraft} disabled={saved === undefined || pending} onChange={(event) => {
            setGoalTurnsDraft(event.target.value)
            setError('')
            setConfirmed(false)
          }} />
      </label>
      <label className="settings-row settings-toggle-row">
        <span className="settings-label">Persistent bash shell</span>
        <input type="checkbox" className="settings-switch" checked={persistentShell} disabled={saved === undefined || pending}
          onChange={(event) => {
            setPersistentShell(event.target.checked)
            setError('')
            setConfirmed(false)
          }} />
      </label>
      <p id={hint} className="settings-detail">One step is a model request and its tool calls (1–1000, default 100). Goal max continuations caps automatic /goal runs before pausing (1–200, default 20). Applies from the next Native turn. Persistent shell keeps cwd, env, and functions across bash calls (reset on exit/timeout; read-only mode always uses one-shot sandbox).</p>
      <div className="chat-defaults-actions">
        <button type="submit" className={canSave ? 'btn btn-xs btn-primary' : 'btn btn-xs'} disabled={!canSave}>Save turn limit</button>
        {confirmed && <span role="status" className="settings-saved">Turn limit saved</span>}
      </div>
      {error && <p role="alert">{error}</p>}
    </form>
  </section>
}
