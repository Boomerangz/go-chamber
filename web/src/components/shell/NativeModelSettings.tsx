import { useEffect, useState, type FormEvent } from 'react'
import {
  deleteNativeModelProfile,
  getNativeModelSettings,
  saveNativeModelDefault,
  saveNativeModelProfile,
  type NativeModelDefault,
  type NativeModelProfile,
} from '../../lib/api'
import { useSessionStore } from '../../stores/session'
import { describeError } from '../../stores/notices'

export default function NativeModelSettings() {
  const activeId = useSessionStore((s) => s.activeId)
  const [profiles, setProfiles] = useState<NativeModelProfile[]>([])
  const [personal, setPersonal] = useState<NativeModelDefault>({})
  const [projectRoot, setProjectRoot] = useState('')
  const [projectDef, setProjectDef] = useState<NativeModelDefault>({})

  const [profId, setProfId] = useState('')
  const [profName, setProfName] = useState('')
  const [profModel, setProfModel] = useState('')
  const [profEffort, setProfEffort] = useState('')
  const [profSteps, setProfSteps] = useState('0')
  const [profPref, setProfPref] = useState(false)

  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const reload = (signal?: AbortSignal) => {
    void getNativeModelSettings(activeId ?? undefined, signal).then(
      (res) => {
        if (signal?.aborted) return
        setProfiles(res.profiles)
        setPersonal(res.personal ?? {})
        setProjectRoot(res.projectRoot ?? '')
        setProjectDef(res.project ?? {})
      },
      (err: unknown) => {
        if (!signal?.aborted) setError(describeError(err))
      },
    )
  }

  useEffect(() => {
    const controller = new AbortController()
    reload(controller.signal)
    return () => controller.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeId])

  const saveProfile = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await saveNativeModelProfile({
        id: profId.trim(),
        name: profName.trim(),
        model: profModel.trim(),
        effort: profEffort.trim() || undefined,
        stepLimit: Number(profSteps) || 0,
        preferred: profPref,
      })
      setProfId('')
      setProfName('')
      setProfModel('')
      setProfEffort('')
      setProfSteps('0')
      setProfPref(false)
      reload()
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-label="Native model profiles and defaults" data-setting="native-model-profiles" tabIndex={-1}>
      <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
        <div>
          <strong>Model profiles</strong>
          {profiles.length === 0 ? (
            <div style={{ color: 'var(--ink-3)', fontSize: '13px' }}>No profiles saved yet</div>
          ) : (
            <ul style={{ listStyle: 'none', padding: 0, margin: '6px 0' }}>
              {profiles.map((p) => (
                <li key={p.id} style={{ display: 'flex', alignItems: 'center', gap: '8px', padding: '4px 0' }}>
                  <span>
                    {p.preferred ? '★ ' : ''}
                    <strong>{p.name}</strong> (<code className="mono">{p.model}</code>
                    {p.effort ? ` · ${p.effort}` : ''}
                    {p.stepLimit ? ` · ${p.stepLimit} steps` : ''})
                  </span>
                  <button
                    type="button"
                    className="btn btn-ghost btn-xs"
                    disabled={busy}
                    onClick={() => {
                      setBusy(true)
                      void deleteNativeModelProfile(p.id)
                        .then(() => reload())
                        .catch((err: unknown) => setError(describeError(err)))
                        .finally(() => setBusy(false))
                    }}
                  >
                    Delete
                  </button>
                </li>
              ))}
            </ul>
          )}
          <form onSubmit={(e) => void saveProfile(e)} style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', alignItems: 'center' }}>
            <input className="field field-sm" placeholder="id (e.g. fast)" value={profId} onChange={(e) => setProfId(e.target.value)} required />
            <input className="field field-sm" placeholder="Name" value={profName} onChange={(e) => setProfName(e.target.value)} required />
            <input className="field field-sm" placeholder="provider:model" value={profModel} onChange={(e) => setProfModel(e.target.value)} required />
            <input className="field field-sm" placeholder="effort" value={profEffort} onChange={(e) => setProfEffort(e.target.value)} />
            <input className="field field-sm" type="number" min={0} max={1000} placeholder="steps" value={profSteps} onChange={(e) => setProfSteps(e.target.value)} />
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: '4px' }}>
              <input type="checkbox" checked={profPref} onChange={(e) => setProfPref(e.target.checked)} /> Preferred
            </label>
            <button type="submit" className="btn btn-xs" disabled={busy}>
              Save profile
            </button>
          </form>
        </div>

        <div data-setting="native-model-defaults">
          <strong>Personal default</strong>
          <div style={{ display: 'flex', gap: '6px', marginTop: '4px', flexWrap: 'wrap' }}>
            <input
              className="field field-sm"
              placeholder="provider:model"
              value={personal.model ?? ''}
              onChange={(e) => setPersonal({ ...personal, model: e.target.value })}
            />
            <input
              className="field field-sm"
              placeholder="effort"
              value={personal.effort ?? ''}
              onChange={(e) => setPersonal({ ...personal, effort: e.target.value })}
            />
            <input
              className="field field-sm"
              type="number"
              min={0}
              max={1000}
              placeholder="steps"
              aria-label="Personal default step limit"
              value={personal.stepLimit ?? ''}
              onChange={(e) => {
                const raw = e.target.value
                setPersonal({ ...personal, stepLimit: raw === '' ? 0 : Math.max(0, Number(raw) || 0) })
              }}
            />
            <button
              type="button"
              className="btn btn-xs"
              disabled={busy}
              onClick={() => {
                setBusy(true)
                void saveNativeModelDefault('personal', personal)
                  .then(() => reload())
                  .catch((err: unknown) => setError(describeError(err)))
                  .finally(() => setBusy(false))
              }}
            >
              Save personal
            </button>
          </div>
          {projectRoot && (
            <div style={{ marginTop: '8px' }}>
              <strong>Project default</strong> (<code className="mono">{projectRoot}</code>)
              <div style={{ display: 'flex', gap: '6px', marginTop: '4px', flexWrap: 'wrap' }}>
                <input
                  className="field field-sm"
                  placeholder="provider:model"
                  value={projectDef.model ?? ''}
                  onChange={(e) => setProjectDef({ ...projectDef, model: e.target.value })}
                />
                <input
                  className="field field-sm"
                  placeholder="effort"
                  value={projectDef.effort ?? ''}
                  onChange={(e) => setProjectDef({ ...projectDef, effort: e.target.value })}
                />
                <input
                  className="field field-sm"
                  type="number"
                  min={0}
                  max={1000}
                  placeholder="steps"
                  aria-label="Project default step limit"
                  value={projectDef.stepLimit ?? ''}
                  onChange={(e) => {
                    const raw = e.target.value
                    setProjectDef({ ...projectDef, stepLimit: raw === '' ? 0 : Math.max(0, Number(raw) || 0) })
                  }}
                />
                <button
                  type="button"
                  className="btn btn-xs"
                  disabled={busy || !activeId}
                  onClick={() => {
                    if (!activeId) return
                    setBusy(true)
                    void saveNativeModelDefault('project', projectDef, activeId)
                      .then(() => reload())
                      .catch((err: unknown) => setError(describeError(err)))
                      .finally(() => setBusy(false))
                  }}
                >
                  Save project
                </button>
              </div>
            </div>
          )}
        </div>
        {error && <span className="error" role="alert">{error}</span>}
      </div>
    </section>
  )
}
