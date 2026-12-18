import { useEffect, useId, useState, type FormEvent } from 'react'
import { getNativeRuntimeSettings, saveNativeRuntimeSettings } from '../../lib/api'
import { describeError } from '../../stores/notices'

export default function NativeRuntimeSettings() {
  const hint = useId()
  const [saved, setSaved] = useState<{ turnStepLimit: number; persistentShell: boolean; retryMaxAttempts: number }>()
  const [draft, setDraft] = useState('')
  const [retryDraft, setRetryDraft] = useState('3')
  const [persistentShell, setPersistentShell] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [confirmed, setConfirmed] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    void getNativeRuntimeSettings(controller.signal).then(({ turnStepLimit, persistentShell: ps, retryMaxAttempts }) => {
      if (controller.signal.aborted) return
      const nextPs = Boolean(ps)
      const nextRetry = retryMaxAttempts ?? 3
      setSaved({ turnStepLimit, persistentShell: nextPs, retryMaxAttempts: nextRetry })
      setDraft(String(turnStepLimit))
      setRetryDraft(String(nextRetry))
      setPersistentShell(nextPs)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
  }, [])

  const limit = Number(draft)
  const retry = Number(retryDraft)
  const changed = saved !== undefined && (limit !== saved.turnStepLimit || persistentShell !== saved.persistentShell || retry !== saved.retryMaxAttempts)
  const canSave = changed && !pending && Number.isInteger(limit) && limit >= 1 && limit <= 1000 && Number.isInteger(retry) && retry >= 1 && retry <= 5
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!canSave) return
    setPending(true)
    setError('')
    try {
      const payload: { turnStepLimit: number; persistentShell: boolean; retryMaxAttempts?: number } = {
        turnStepLimit: limit,
        persistentShell,
      }
      if (retry !== saved.retryMaxAttempts) {
        payload.retryMaxAttempts = retry
      }
      const { turnStepLimit, persistentShell: ps, retryMaxAttempts } = await saveNativeRuntimeSettings(payload)
      const nextPs = Boolean(ps)
      const nextRetry = retryMaxAttempts ?? retry
      setSaved({ turnStepLimit, persistentShell: nextPs, retryMaxAttempts: nextRetry })
      setDraft(String(turnStepLimit))
      setRetryDraft(String(nextRetry))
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
      <label className="settings-row settings-toggle-row">
        <span className="settings-label">Persistent bash shell</span>
        <input type="checkbox" className="settings-switch" checked={persistentShell} disabled={saved === undefined || pending}
          onChange={(event) => {
            setPersistentShell(event.target.checked)
            setError('')
            setConfirmed(false)
          }} />
      </label>
      <p id={hint} className="settings-detail">One step is a model request and its tool calls. Applies from the next Native turn, including subagents. Range: 1–1000 (default: 100). Persistent shell keeps cwd, env, and functions across bash calls (reset on exit/timeout; read-only mode always uses one-shot sandbox).</p>
      <div className="chat-defaults-actions">
        <button type="submit" className={canSave ? 'btn btn-xs btn-primary' : 'btn btn-xs'} disabled={!canSave}>Save turn limit</button>
        {confirmed && <span role="status" className="settings-saved">Turn limit saved</span>}
      </div>
      {error && <p role="alert">{error}</p>}
    </form>
  </section>
}
