import { useEffect, useId, useState, type FormEvent } from 'react'
import { getNativeRuntimeSettings, saveNativeRuntimeSettings } from '../../lib/api'
import { describeError } from '../../stores/notices'

export default function NativeRuntimeSettings() {
  const hint = useId()
  const [saved, setSaved] = useState<{ turnStepLimit: number; persistentShell: boolean }>()
  const [draft, setDraft] = useState('')
  const [persistentShell, setPersistentShell] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [confirmed, setConfirmed] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    void getNativeRuntimeSettings(controller.signal).then(({ turnStepLimit, persistentShell: ps }) => {
      if (controller.signal.aborted) return
      const nextPs = Boolean(ps)
      setSaved({ turnStepLimit, persistentShell: nextPs })
      setDraft(String(turnStepLimit))
      setPersistentShell(nextPs)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
  }, [])

  const limit = Number(draft)
  const changed = saved !== undefined && (limit !== saved.turnStepLimit || persistentShell !== saved.persistentShell)
  const canSave = changed && !pending && Number.isInteger(limit) && limit >= 1 && limit <= 1000
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!canSave) return
    setPending(true)
    setError('')
    try {
      const { turnStepLimit, persistentShell: ps } = await saveNativeRuntimeSettings({ turnStepLimit: limit, persistentShell })
      const nextPs = Boolean(ps)
      setSaved({ turnStepLimit, persistentShell: nextPs })
      setDraft(String(turnStepLimit))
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
        <span className="settings-label">Persistent bash shell</span>
        <input type="checkbox" checked={persistentShell} disabled={saved === undefined || pending}
          onChange={(event) => {
            setPersistentShell(event.target.checked)
            setError('')
            setConfirmed(false)
          }} />
      </label>
      <p id={hint}>One step is a model request and its tool calls. Applies from the next Native turn, including subagents. Range: 1–1000 (default: 100). Persistent shell keeps cwd, env, and functions across bash calls (reset on exit/timeout; read-only mode always uses one-shot sandbox).</p>
      <div className="chat-defaults-actions">
        <button type="submit" className="btn btn-xs" disabled={!canSave}>Save turn limit</button>
        {confirmed && <span role="status">Turn limit saved</span>}
      </div>
      {error && <p role="alert">{error}</p>}
    </form>
  </section>
}
