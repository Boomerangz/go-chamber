import { useEffect, useId, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

export default function NativeCompactionSettings() {
  const activeSessionId = useSessionStore((s) => s.activeId)
  const location = activeSessionId ? { session: activeSessionId } : undefined
  const hint = useId()
  const [view, setView] = useState<api.NativeCompactionView | null>(null)
  const [scope, setScope] = useState<api.AgentPresetScope>('personal')
  const [enabled, setEnabled] = useState(true)
  const [threshold, setThreshold] = useState(60)
  const [clearTools, setClearTools] = useState(true)
  const [saving, setSaving] = useState(false)
  const [confirmed, setConfirmed] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    void api.getNativeCompaction(activeSessionId ? { session: activeSessionId } : undefined, controller.signal).then(
      (res) => {
        if (controller.signal.aborted) return
        setView(res)
        const nextScope: api.AgentPresetScope = scope === 'project' && !res.project ? 'personal' : scope
        if (nextScope !== scope) setScope(nextScope)
        const source = nextScope === 'project' ? res.effective : res.personal
        setEnabled(source.enabled)
        setThreshold(source.thresholdPercent)
        setClearTools(source.clearToolOutputs)
        setError('')
      },
      (err: unknown) => {
        if (!controller.signal.aborted) setError(describeError(err))
      },
    )
    return () => controller.abort()
    // scope only picks which view is mirrored into form fields on session change.
  }, [activeSessionId]) // eslint-disable-line react-hooks/exhaustive-deps

  const switchScope = (next: api.AgentPresetScope) => {
    setScope(next)
    setConfirmed('')
    setError('')
    if (!view) return
    const source = next === 'project' ? view.effective : view.personal
    setEnabled(source.enabled)
    setThreshold(source.thresholdPercent)
    setClearTools(source.clearToolOutputs)
  }

  const baseline = view ? (scope === 'project' ? view.effective : view.personal) : null
  const changed = baseline !== null && (
    enabled !== baseline.enabled ||
    threshold !== baseline.thresholdPercent ||
    clearTools !== baseline.clearToolOutputs
  )
  const validThreshold = Number.isInteger(threshold) && threshold >= 50 && threshold <= 95
  const canSave = changed && validThreshold && !saving

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!canSave) return
    setSaving(true)
    setError('')
    setConfirmed('')
    try {
      const next = await api.saveNativeCompaction(scope, {
        enabled,
        thresholdPercent: threshold,
        clearToolOutputs: clearTools,
      }, location)
      setView(next)
      const source = scope === 'project' ? next.effective : next.personal
      setEnabled(source.enabled)
      setThreshold(source.thresholdPercent)
      setClearTools(source.clearToolOutputs)
      setConfirmed(scope === 'project' ? 'Project compaction saved' : 'Compaction saved')
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const resetProject = async () => {
    if (!view?.project || saving) return
    setSaving(true)
    setError('')
    setConfirmed('')
    try {
      const next = await api.saveNativeCompaction('project', {}, location)
      setView(next)
      setEnabled(next.personal.enabled)
      setThreshold(next.personal.thresholdPercent)
      setClearTools(next.personal.clearToolOutputs)
      setConfirmed('Reset to personal defaults')
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <section aria-label="Auto-compaction" data-setting="auto-compact" tabIndex={-1}>
      <div className="native-section-head">
        <div>
          <h4 className="section-title">Auto-compact</h4>
          <p className="settings-detail">Control when Native automatically clears old tool results and summarizes earlier history.</p>
        </div>
        {view?.project && (
          <div className="segmented" role="radiogroup" aria-label="Compaction scope">
            <button type="button" role="radio" aria-checked={scope === 'personal'} onClick={() => switchScope('personal')}>Personal</button>
            <button type="button" role="radio" aria-checked={scope === 'project'} onClick={() => switchScope('project')}>
              Project{view.projectOverride ? ' · custom' : ''}
            </button>
          </div>
        )}
      </div>
      {scope === 'project' && view?.project && (
        <p className="settings-detail">
          Project: <code>{view.project}</code>
          {view.projectOverride ? ' (overriding personal defaults)' : ' (inheriting personal defaults)'}
        </p>
      )}
      <form className="chat-defaults-form" onSubmit={(e) => void save(e)}>
        <label className="settings-row settings-toggle-row">
          <span className="settings-row-copy">
            <span className="settings-label">Auto-compact context</span>
            <span className="settings-detail">Summarize older turns when the context window passes the threshold.</span>
          </span>
          <input
            type="checkbox"
            className="settings-switch"
            aria-label="Auto-compact context"
            checked={enabled}
            disabled={!view || saving}
            onChange={(e) => { setEnabled(e.target.checked); setConfirmed(''); setError('') }}
          />
        </label>

        <div className="settings-row">
          <div className="settings-row-copy">
            <label className="settings-label" htmlFor={`${hint}-threshold`}>Compaction threshold</label>
            <p className="settings-detail" id={hint}>Trigger compaction when context exceeds this share of the model window (50–95%, default 60%).</p>
          </div>
          <div className="native-threshold-control">
            <input
              type="range"
              aria-label="Compaction threshold slider"
              min={50}
              max={95}
              step={5}
              value={threshold}
              disabled={!view || saving}
              onChange={(e) => { setThreshold(Number(e.target.value)); setConfirmed(''); setError('') }}
            />
            <div className="native-threshold-num">
              <input
                id={`${hint}-threshold`}
                className="field field-sm"
                type="number"
                aria-label="Compaction threshold percent"
                min={50}
                max={95}
                step={1}
                value={threshold}
                disabled={!view || saving}
                onChange={(e) => { setThreshold(Number(e.target.value)); setConfirmed(''); setError('') }}
              />
              <span className="settings-detail">%</span>
            </div>
          </div>
        </div>

        <label className="settings-row settings-toggle-row">
          <span className="settings-row-copy">
            <span className="settings-label">Clear old tool outputs first</span>
            <span className="settings-detail">Drop older tool outputs at the threshold before calling the model to summarize.</span>
          </span>
          <input
            type="checkbox"
            className="settings-switch"
            aria-label="Clear old tool outputs first"
            checked={clearTools}
            disabled={!view || saving}
            onChange={(e) => { setClearTools(e.target.checked); setConfirmed(''); setError('') }}
          />
        </label>

        <div className="chat-defaults-actions">
          <button type="submit" className={canSave ? 'btn btn-xs btn-primary' : 'btn btn-xs'} disabled={!canSave}>
            {saving ? 'Saving…' : 'Save compaction'}
          </button>
          {scope === 'project' && view?.projectOverride && (
            <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void resetProject()}>
              Reset to personal
            </button>
          )}
          {confirmed && <span role="status" className="settings-saved">{confirmed}</span>}
        </div>
        {error && <p role="alert" className="settings-error">{error}</p>}
      </form>
    </section>
  )
}
