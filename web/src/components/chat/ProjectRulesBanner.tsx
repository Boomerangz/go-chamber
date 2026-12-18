import { useEffect, useState } from 'react'
import * as api from '../../lib/api'
import { describeError } from '../../stores/notices'

export function ProjectRulesBanner({ sessionId, enabled }: { sessionId: string; enabled: boolean }) {
  const [change, setChange] = useState<api.NativePermissionFileChange | null>(null)
  const [dismissedVersion, setDismissedVersion] = useState('')
  const [preview, setPreview] = useState<api.NativePermissionFile | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!enabled) return
    let active = true
    api.listNativePermissionRules(sessionId).then(
      (res) => {
        if (!active) return
        setChange(res.projectFileChanged ?? null)
        setPreview(null)
        setError('')
      },
      () => {
        if (active) setChange(null)
      },
    )
    return () => {
      active = false
    }
  }, [sessionId, enabled])

  if (!enabled || !change || dismissedVersion === `${change.source}:${change.version}`) return null

  const openPreview = async () => {
    setBusy(true)
    setError('')
    try {
      setPreview(await api.previewNativePermissionFile(sessionId))
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const apply = async () => {
    if (!preview) return
    setBusy(true)
    setError('')
    try {
      const updated = await api.applyNativePermissionFile(sessionId, preview.version)
      setChange(updated.projectFileChanged ?? null)
      setPreview(null)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="project-rules-banner" role="status" aria-label="Project permission rules changed">
      <div className="project-rules-banner-row">
        <span>
          Project rules changed (<code>{change.source}</code>) — review &amp; apply
        </span>
        <div className="chat-defaults-actions">
          {!preview && (
            <button type="button" className="btn btn-xs btn-primary" disabled={busy} onClick={() => void openPreview()}>
              {busy ? 'Loading…' : 'Review & apply'}
            </button>
          )}
          <button
            type="button"
            className="btn btn-xs"
            disabled={busy}
            onClick={() => setDismissedVersion(`${change.source}:${change.version}`)}
          >
            Dismiss
          </button>
        </div>
      </div>
      {error && <p role="alert" className="settings-label">{error}</p>}
      {preview && (
        <div className="project-rules-preview">
          <ol className="permission-file-rules">
            {preview.rules.map((r, i) => (
              <li key={i}>
                <strong>{r.effect}</strong> · <code>{r.tool}</code> · <code>{r.resource}</code>
                {r.literal ? ' · Exact' : ''}
              </li>
            ))}
          </ol>
          <div className="chat-defaults-actions">
            <button type="button" className="btn btn-xs btn-primary" disabled={busy} onClick={() => void apply()}>
              {busy ? 'Applying…' : 'Apply repository rules'}
            </button>
            <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setPreview(null)}>
              Cancel
            </button>
          </div>
        </div>
      )}
    </div>
  )
}
