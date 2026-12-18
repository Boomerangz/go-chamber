import { useEffect, useState, type FormEvent } from 'react'
import { listNativeLSP, removeNativeLSP, saveNativeLSP, type LSPServer, type NativeLSPList } from '../../lib/api'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

function parsePairs(text: string, label: string): { ok: true; value: Record<string, string> } | { ok: false; error: string } {
  const out: Record<string, string> = {}
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line) continue
    const idx = line.indexOf('=')
    if (idx <= 0) {
      return { ok: false, error: `${label}: expected KEY=VALUE on line "${line}"` }
    }
    const key = line.slice(0, idx).trim()
    const val = line.slice(idx + 1).trim()
    if (!key || !val) {
      return { ok: false, error: `${label}: key and value must be non-empty on line "${line}"` }
    }
    if (Object.prototype.hasOwnProperty.call(out, key)) {
      return { ok: false, error: `${label}: duplicate key "${key}"` }
    }
    out[key] = val
  }
  return { ok: true, value: out }
}

function formatPairs(map?: Record<string, string>): string {
  if (!map) return ''
  return Object.entries(map).map(([k, v]) => `${k}=${v}`).join('\n')
}

export default function NativeLSPSettings() {
  const activeId = useSessionStore((s) => s.activeId)
  const [data, setData] = useState<NativeLSPList>({ servers: [] })
  const [editing, setEditing] = useState(false)
  const [fixed, setFixed] = useState(false)
  const [scope, setScope] = useState<'personal' | 'project'>('personal')
  const [name, setName] = useState('')
  const [enabled, setEnabled] = useState(true)
  const [command, setCommand] = useState('')
  const [argsText, setArgsText] = useState('')
  const [extText, setExtText] = useState('.go=go')
  const [envText, setEnvText] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let live = true
    void listNativeLSP(activeId ?? undefined)
      .then((res) => { if (live) { setData(res); setError('') } })
      .catch((err: unknown) => { if (live) setError(describeError(err)) })
    return () => { live = false }
  }, [activeId])

  const startNew = () => {
    setEditing(true)
    setFixed(false)
    setScope('personal')
    setName('')
    setEnabled(true)
    setCommand('')
    setArgsText('')
    setExtText('.go=go')
    setEnvText('')
    setError('')
  }

  const startEdit = (srv: LSPServer) => {
    setEditing(true)
    setFixed(true)
    setScope(srv.scope === 'project' ? 'project' : 'personal')
    setName(srv.name)
    setEnabled(srv.enabled)
    setCommand(srv.command)
    setArgsText((srv.args ?? []).join('\n'))
    setExtText(formatPairs(srv.extensions))
    setEnvText(formatPairs(srv.env))
    setError('')
  }

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (pending) return
    const parsedExt = parsePairs(extText, 'Extensions')
    if (!parsedExt.ok) {
      setError(parsedExt.error)
      return
    }
    const parsedEnv = parsePairs(envText, 'Host env mappings')
    if (!parsedEnv.ok) {
      setError(parsedEnv.error)
      return
    }
    setPending(true)
    setError('')
    try {
      const args = argsText.split('\n').map((s) => s.trim()).filter(Boolean)
      const next = await saveNativeLSP(
        scope,
        {
          name: name.trim(),
          enabled,
          command: command.trim(),
          args,
          extensions: parsedExt.value,
          env: Object.keys(parsedEnv.value).length ? parsedEnv.value : undefined,
        },
        activeId ?? undefined,
      )
      setData(next)
      setEditing(false)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  const onDelete = async (srv: LSPServer) => {
    setPending(true)
    setError('')
    try {
      const next = await removeNativeLSP(srv.scope === 'project' ? 'project' : 'personal', srv.name, activeId ?? undefined)
      setData(next)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <section className="settings-block" data-setting="lsp" aria-label="Language servers (LSP)">
      <div className="settings-row">
        <div>
          <h4 className="section-title">Language servers (LSP)</h4>
          <p className="settings-detail">
            Configure local stdio language servers for Native semantic navigation (goToDefinition, findReferences, goToImplementation, hover).
            Servers run as local host processes without a sandbox; env mappings reference host variable names only. Changes apply on the next turn.
          </p>
        </div>
        {!editing && (
          <button type="button" className="btn btn-sm" onClick={startNew}>Add LSP server</button>
        )}
      </div>

      {error && <p role="alert">{error}</p>}

      {data.servers.length === 0 && !editing && (
        <p className="settings-detail">No language servers configured. Servers are not installed automatically.</p>
      )}

      {data.servers.length > 0 && (
        <ul className="settings-list">
          {data.servers.map((srv) => (
            <li key={`${srv.scope ?? 'personal'}:${srv.name}`} className="settings-list-item">
              <div>
                <strong>{srv.name}</strong> ({srv.scope ?? 'personal'}) · <code>{srv.command}</code> ·{' '}
                <span>{Object.entries(srv.extensions).map(([k, v]) => `${k}=${v}`).join(', ')}</span>
                {!srv.enabled && <span className="muted"> · disabled</span>}
              </div>
              <div className="settings-list-actions">
                <button type="button" className="btn btn-xs" disabled={pending} onClick={() => startEdit(srv)}>Edit</button>
                <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void onDelete(srv)}>Delete</button>
              </div>
            </li>
          ))}
        </ul>
      )}

      {editing && (
        <form className="settings-form" onSubmit={(e) => void submit(e)}>
          <label>
            LSP server name
            <input className="field" value={name} disabled={pending || fixed} placeholder="gopls" onChange={(e) => setName(e.target.value)} />
          </label>
          <label>
            LSP scope
            <select className="field" value={scope} disabled={pending || fixed} onChange={(e) => setScope(e.target.value as 'personal' | 'project')}>
              <option value="personal">Personal</option>
              <option value="project" disabled={!data.project}>Project{data.project ? ` (${data.project})` : ' (open a project session)'}</option>
            </select>
          </label>
          <label className="settings-check">
            <input type="checkbox" checked={enabled} disabled={pending} onChange={(e) => setEnabled(e.target.checked)} /> Enabled
          </label>
          <label>
            Command
            <input className="field" value={command} disabled={pending} placeholder="gopls" onChange={(e) => setCommand(e.target.value)} />
          </label>
          <label>
            Arguments (one per line)
            <textarea className="field" rows={2} value={argsText} disabled={pending} placeholder="serve" onChange={(e) => setArgsText(e.target.value)} />
          </label>
          <label>
            Extensions (.ext=languageId, one per line)
            <textarea className="field" rows={2} value={extText} disabled={pending} placeholder=".go=go" onChange={(e) => setExtText(e.target.value)} />
          </label>
          <label>
            Host env mappings (CHILD=HOST_VAR, one per line)
            <textarea className="field" rows={2} value={envText} disabled={pending} onChange={(e) => setEnvText(e.target.value)} />
          </label>
          <div className="fork-dialog-actions">
            <button type="button" className="btn btn-ghost" disabled={pending} onClick={() => setEditing(false)}>Cancel</button>
            <button type="submit" className="btn btn-primary" disabled={pending || !name.trim() || !command.trim()}>Save LSP server</button>
          </div>
        </form>
      )}
    </section>
  )
}
