import { useEffect, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { downloadText } from '../../lib/download'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

const initialRule: api.NativePermissionRule = { id: 0, scope: 'personal', tool: '', resource: '', literal: false, effect: 'deny' }
const effects = { allow: 'Allow', ask: 'Ask', deny: 'Deny' } as const

export default function NativePermissionSettings() {
  const session = useSessionStore((state) => state.activeId)
  const [expanded, setExpanded] = useState(false)
  return <section aria-label="Native permissions" className="settings-permissions">
    <h4 className="section-title">
      <button type="button" className="btn btn-xs" data-setting="permissions" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        Native permission rules
      </button>
    </h4>
    {expanded && <PermissionRules key={session ?? ''} session={session} />}
  </section>
}

function PermissionRules({ session }: { session: string | null }) {
  const [state, setState] = useState<api.NativePermissionRules>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [draft, setDraft] = useState<api.NativePermissionRule | null>(null)
  useEffect(() => {
    let current = true
    api.listNativePermissionRules(session).then(
      (rules) => { if (current) setState(rules) },
      (err: unknown) => { if (current) setError(describeError(err)) },
    )
    return () => { current = false }
  }, [session])

  const mutate = async (request: Promise<api.NativePermissionRules>) => {
    setBusy(true)
    setError('')
    try {
      setState(await request)
      setDraft(null)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }
  const save = (event: FormEvent, value: api.NativePermissionRule) => {
    event.preventDefault()
    void mutate(api.saveNativePermissionRule(session, value))
  }
  const change = (value: Partial<api.NativePermissionRule>) => {
    setDraft((rule) => rule && { ...rule, ...value })
  }

  return <>
    {error && <p role="alert" className="settings-label">{error}</p>}
    {!state && !error && <p role="status" className="settings-label">Loading permission rules…</p>}
    {state && <>
      {state.project && <p className="settings-label permission-resource">{state.project}</p>}
      {(state.rules.length > 0 || state.appliedFile) && <p className="settings-label">The last matching rule applies. Repository rules follow personal rules, then local project rules apply.</p>}
      {state.project && <RepositoryRules session={session} state={state} onUpdate={setState} disabled={busy} />}
      {state.rules.map((rule) => <div className="permission-rule" key={rule.id} role="group" aria-label={`${rule.tool} ${rule.resource}, ${rule.scope}`}>
        <p><strong>{effects[rule.effect]}</strong> · {rule.scope === 'project' ? 'Project' : 'Personal'} · <code>{rule.tool}</code></p>
        <p className="permission-resource"><code>{rule.resource}</code> · {rule.literal ? 'Exact' : 'Pattern'}</p>
        <div className="chat-defaults-actions">
          <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setDraft(rule)}>Edit rule</button>
          <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void mutate(api.removeNativePermissionRule(session, rule))}>Remove rule</button>
        </div>
      </div>)}
      {draft ? <form aria-label="Permission rule" className="chat-defaults-form permission-rule" onSubmit={(event) => save(event, draft)}>
        <label className="settings-row">Scope
          <select className="field" disabled={busy || !!draft.id} value={draft.scope} onChange={(event) => change({ scope: event.target.value as api.NativePermissionRule['scope'] })}>
            <option value="personal">Personal</option>
            {state.project && <option value="project">Project</option>}
          </select>
        </label>
        <label className="settings-row">Tool
          <input className="field" disabled={busy} required maxLength={128} placeholder="write or mcp_*" value={draft.tool} onChange={(event) => change({ tool: event.target.value })} />
        </label>
        <label className="settings-row">Resource
          <input className="field" disabled={busy} required maxLength={8192} placeholder="Path, command or *" value={draft.resource} onChange={(event) => change({ resource: event.target.value })} />
        </label>
        <label className="settings-row">Match resource
          <select className="field" disabled={busy} value={draft.literal ? 'exact' : 'pattern'} onChange={(event) => change({ literal: event.target.value === 'exact' })}>
            <option value="pattern">Pattern (* and ?)</option><option value="exact">Exact</option>
          </select>
        </label>
        <label className="settings-row">Effect
          <select className="field" disabled={busy} value={draft.effect} onChange={(event) => change({ effect: event.target.value as api.NativePermissionRule['effect'] })}>
            {Object.entries(effects).map(([value, name]) => <option key={value} value={value}>{name}</option>)}
          </select>
        </label>
        {draft.effect === 'allow' && draft.tool.trim() === 'bash' && (
          <p className="settings-label">Bash allow patterns must start with a concrete command (for example <code>go test *</code>) without shell operators.</p>
        )}
        <div className="chat-defaults-actions">
          <button type="submit" className="btn btn-xs" disabled={busy}>Save rule</button>
          <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setDraft(null)}>Cancel</button>
        </div>
      </form> : <div><button type="button" className="btn btn-xs" disabled={busy} onClick={() => setDraft(initialRule)}>Add rule</button></div>}
    </>}
  </>
}

function RepositoryRules({ session, state, onUpdate, disabled }: {
  session: string | null
  state: api.NativePermissionRules
  onUpdate: (state: api.NativePermissionRules) => void
  disabled: boolean
}) {
  const [preview, setPreview] = useState<api.NativePermissionFile>()
  const [error, setError] = useState('')
  const [working, setWorking] = useState(false)
  const busy = disabled || working
  const exportable = [
    ...(state.appliedFile?.rules ?? []),
    ...state.rules.filter((rule) => rule.scope === 'project'),
  ]
  const review = async () => {
    setWorking(true)
    setError('')
    setPreview(undefined)
    try {
      setPreview(await api.previewNativePermissionFile(session))
    } catch (err) {
      setError(describeError(err))
    } finally {
      setWorking(false)
    }
  }
  const update = async (request: Promise<api.NativePermissionRules>) => {
    setWorking(true)
    setError('')
    setPreview(undefined)
    try {
      onUpdate(await request)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setWorking(false)
    }
  }
  const download = () => {
    const rules = exportable.map(({ tool, resource, literal, effect }) => ({ tool, resource, literal, effect }))
    downloadText('native-permissions.json', JSON.stringify({ rules }, null, 2) + '\n', 'application/json')
  }

  return <div className="permission-rule" role="group" aria-label="Repository permission file">
    {state.projectFileChanged && !preview && (
      <div role="status" className="permission-changed-banner">
        <span>Project rules changed (<code>{state.projectFileChanged.source}</code>) — review &amp; apply</span>{' '}
        <button type="button" className="btn btn-xs btn-primary" disabled={busy} onClick={() => void review()}>Review &amp; apply</button>
      </div>
    )}
    <div className="chat-defaults-actions">
      <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void review()}>Review repository rules</button>
      {exportable.length > 0 && <button type="button" className="btn btn-xs" disabled={busy} onClick={download}>Export project rules</button>}
    </div>
    {state.appliedFile && <>
      <p role="status">Repository rules applied</p>
      <details>
        <summary>{state.appliedFile.source}</summary>
        <PermissionFileRules rules={state.appliedFile.rules} />
      </details>
      <div><button type="button" className="btn btn-xs" disabled={busy} onClick={() => void update(api.clearNativePermissionFile(session))}>Clear applied repository rules</button></div>
    </>}
    {error && <p role="alert" className="settings-label">{error}</p>}
    {preview && <div className="permission-rule" role="group" aria-label="Repository rules preview">
      <p><code>{preview.source}</code></p>
      <PermissionFileRules rules={preview.rules} />
      {preview.warnings?.map((warning, index) => <p key={index} className="settings-label">{warning}</p>)}
      <div className="chat-defaults-actions">
        <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void update(api.applyNativePermissionFile(session, preview.version))}>Apply repository rules</button>
        <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setPreview(undefined)}>Cancel preview</button>
      </div>
    </div>}
  </div>
}

function PermissionFileRules({ rules }: { rules: api.NativePermissionRule[] }) {
  if (!rules.length) return <p className="settings-label">No compatible rules in this file.</p>
  return <ol className="permission-file-rules">{rules.map((rule, index) => <li className="permission-resource" key={index}>
    <strong>{effects[rule.effect]}</strong> · <code>{rule.tool}</code> · <code>{rule.resource}</code>{rule.literal ? ' · Exact' : ''}
  </li>)}</ol>
}
