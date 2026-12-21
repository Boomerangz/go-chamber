import { useEffect, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { useSessionStore } from '../../stores/session'
import { describeError } from '../../stores/notices'

interface Draft {
  fixed: boolean
  name: string
  scope: api.NativeMCPScope
  enabled: boolean
  type: 'local' | 'remote'
  address: string
  args: string
  env: string
}

const emptyDraft: Draft = { fixed: false, name: '', scope: 'personal', enabled: true, type: 'local', address: '', args: '', env: '' }

function editDraft(server: api.NativeMCPServer, scope: api.NativeMCPScope): Draft {
  const env = Object.entries(server.env ?? server.headerEnv ?? {}).map(([name, source]) => `${name}=${source}`).join('\n')
  return {
    fixed: true,
    scope,
    name: server.name,
    enabled: server.enabled,
    type: server.url ? 'remote' : 'local',
    address: server.url ?? server.command ?? '',
    args: (server.args ?? []).join('\n'),
    env,
  }
}

function references(input: string): Record<string, string> {
  const result: Record<string, string> = Object.create(null)
  for (const line of input.split('\n').map((s) => s.trim()).filter(Boolean)) {
    const [name, source, extra] = line.split('=')
    if (!name?.trim() || !source?.trim() || extra !== undefined || Object.hasOwn(result, name.trim())) {
      throw new Error('Enter one distinct NAME=VARIABLE reference per line.')
    }
    result[name.trim()] = source.trim()
  }
  return result
}

export default function NativeMCPSettings() {
  const id = useSessionStore((s) => s.activeId)
  return (
    <section aria-label="MCP settings" className="settings-mcp" data-setting="mcp" tabIndex={-1}>
      <ServerSettings key={id ?? ''} id={id} />
    </section>
  )
}

function ServerSettings({ id }: { id: string | null }) {
  const [state, setState] = useState<api.NativeMCPSettings | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [retry, setRetry] = useState(0)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [testingKey, setTestingKey] = useState<string | null>(null)
  const [inspected, setInspected] = useState<Record<string, api.NativeMCPInspectResult>>({})

  useEffect(() => {
    let alive = true
    api.listNativeMCP(id).then(
      (result) => { if (alive) { setState(result); setLoading(false) } },
      (err: unknown) => { if (alive) { setError(describeError(err)); setLoading(false) } },
    )
    return () => { alive = false }
  }, [id, retry])

  useEffect(() => {
    const onMessage = (ev: MessageEvent) => {
      if (ev.origin !== window.location.origin) return
      const data = ev.data as { type?: string } | null
      if (data?.type === 'mcp-oauth:done') {
        setRetry((r) => r + 1)
      }
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [])

  const connectOAuth = async (server: api.NativeMCPServer) => {
    setSaving(true)
    setError('')
    try {
      const { authorizeUrl } = await api.startNativeMCPOAuth(id, server.name, { scope: server.scope })
      window.open(authorizeUrl, '_blank', 'noopener=no,width=560,height=680')
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const inspectServer = async (server: api.NativeMCPServer) => {
    const key = `${server.scope}:${server.name}`
    setTestingKey(key)
    setError('')
    try {
      const res = await api.testNativeMCP(id, { scope: server.scope, name: server.name })
      setInspected((prev) => ({ ...prev, [key]: res }))
    } catch (err) {
      setError(describeError(err))
    } finally {
      setTestingKey(null)
    }
  }

  const mutate = async (op: Promise<api.NativeMCPSettings>, close = false, optimistic?: api.NativeMCPSettings) => {
    const prev = state
    if (optimistic) setState(optimistic)
    setSaving(true)
    setError('')
    try {
      setState(await op)
      if (close) setDraft(null)
    } catch (err) {
      if (optimistic) setState(prev)
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const save = (e: FormEvent, value: Draft) => {
    e.preventDefault()
    try {
      const refs = references(value.env)
      const connection = value.type === 'local'
        ? { command: value.address.trim(), args: value.args === '' ? [] : value.args.split('\n'), env: refs }
        : { url: value.address.trim(), headerEnv: refs }
      void mutate(api.saveNativeMCP(id, { ...connection, name: value.name.trim(), scope: value.scope, enabled: value.enabled }), true)
    } catch (err) {
      setError(describeError(err))
    }
  }

  if (loading) return <p className="settings-detail" role="status">Loading MCP servers…</p>
  if (!state) {
    return <div role="alert">{error} <button type="button" className="btn btn-xs" onClick={() => { setLoading(true); setRetry(retry + 1) }}>Retry</button></div>
  }
  return (
    <>
      <div className="native-section-head">
        <div>
          <h4 className="section-title">MCP servers</h4>
          <p className="settings-detail">
            Connect external Model Context Protocol servers to expose tools to Native.
            {state.project ? <> Project: <code>{state.project}</code>.</> : null}
          </p>
        </div>
        {!draft && (
          <button type="button" className="btn btn-xs btn-primary" disabled={saving} onClick={() => { setDraft(emptyDraft); setError('') }}>
            Add MCP server
          </button>
        )}
      </div>
      {!state.servers.length && !draft && <p className="settings-detail">No MCP servers configured.</p>}
      {state.servers.length > 0 && (
        <div className="native-entity-list">
          {state.servers.map((server) => {
            const scope = server.scope
            const key = `${scope}:${server.name}`
            const oauthConnected = Boolean(state.oauthConnected?.[key])
            const inspect = inspected[key]
            return (
              <div className="native-entity-card mcp-server" key={key} aria-label={`${server.name}, ${scope}`} role="group">
                <div className="native-entity-top">
                  <div className="native-entity-meta">
                    <div className="native-entity-title">
                      <strong>{server.name}</strong>
                      <span className="settings-badge">{scope}</span>
                      <span className="settings-badge">{server.url ? 'remote' : 'local'}</span>
                      {server.url && oauthConnected && <span className="settings-badge">OAuth connected</span>}
                    </div>
                    <code className="mcp-address">{server.url ?? server.command}</code>
                  </div>
                  {scope !== 'startup' ? (
                    <input
                      type="checkbox"
                      className="settings-switch"
                      aria-label={`Enable ${server.name}`}
                      checked={server.enabled}
                      disabled={saving}
                      onChange={(e) => {
                        const nextEnabled = e.target.checked
                        const optimistic: api.NativeMCPSettings = {
                          ...state,
                          servers: state.servers.map((s) => (s.scope === server.scope && s.name === server.name ? { ...s, enabled: nextEnabled } : s)),
                        }
                        void mutate(api.saveNativeMCP(id, { ...server, enabled: nextEnabled }), false, optimistic)
                      }}
                    />
                  ) : (
                    <span className="settings-badge">startup</span>
                  )}
                </div>
                <div className="mcp-actions">
                  <button
                    type="button"
                    className="btn btn-xs"
                    disabled={saving || testingKey === key}
                    onClick={() => void inspectServer(server)}
                  >
                    {testingKey === key ? 'Testing…' : 'Test & inspect tools'}
                  </button>
                  {scope !== 'startup' && (
                    <>
                      <button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft(editDraft(server, scope)); setError('') }}>Edit</button>
                      {server.url && (
                        <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void connectOAuth(server)}>
                          {oauthConnected ? 'Re-authorize OAuth' : 'Connect OAuth'}
                        </button>
                      )}
                      {server.url && oauthConnected && (
                        <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void mutate(api.disconnectNativeMCPOAuth(id, server.name, scope))}>
                          Disconnect OAuth
                        </button>
                      )}
                      <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void mutate(api.removeNativeMCP(id, server), true)}>Remove</button>
                    </>
                  )}
                </div>
                {inspect && (
                  <div className={`hook-test-result${inspect.ok ? ' is-ok' : ' is-err'}`} role="status" aria-label={`MCP inspect result for ${server.name}`}>
                    <div className="hook-test-head">
                      <strong>{inspect.ok ? `Connected · ${inspect.tools.length} tool${inspect.tools.length === 1 ? '' : 's'}` : 'Connection failed'}</strong>
                      <span>{inspect.durationMs} ms</span>
                    </div>
                    {inspect.error && <p className="settings-error">{inspect.error}</p>}
                    {inspect.ok && inspect.tools.length > 0 && (
                      <ul className="mcp-tools-preview">
                        {inspect.tools.map((tool) => (
                          <li key={tool.name}>
                            <code>{tool.name}</code>
                            {tool.description && <span> — {tool.description}</span>}
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
      {error && <p role="alert" className="settings-error">{error}</p>}
      {draft && (
        <ServerForm draft={draft} change={setDraft} project={Boolean(state.project)} saving={saving} onSave={(e) => save(e, draft)} onCancel={() => { setDraft(null); setError('') }} />
      )}
    </>
  )
}

function ServerForm({ draft, change, project, saving, onSave, onCancel }: {
  draft: Draft
  change: (value: Draft) => void
  project: boolean
  saving: boolean
  onSave: (event: FormEvent) => void
  onCancel: () => void
}) {
  return (
    <form className="mcp-form" aria-label="MCP server" onSubmit={onSave}>
      <fieldset disabled={saving}>
        <label>Server name <input className="field field-sm" required pattern={'[a-z0-9_\\-]{1,32}'} readOnly={draft.fixed} value={draft.name} onChange={(e) => change({ ...draft, name: e.target.value })} /></label>
        <label>Scope <select className="field field-sm" disabled={draft.fixed} value={draft.scope} onChange={(e) => change({ ...draft, scope: e.target.value as api.NativeMCPScope })}>
          <option value="personal">Personal</option>
          {project && <option value="project">Project</option>}
        </select></label>
        <label>Transport <select className="field field-sm" value={draft.type} onChange={(e) => change({ ...draft, type: e.target.value as Draft['type'], address: '', env: '' })}>
          <option value="local">Local command</option>
          <option value="remote">Remote HTTP</option>
        </select></label>
        <label>{draft.type === 'local' ? 'Command' : 'Server URL'} <input className="field field-sm" required value={draft.address} onChange={(e) => change({ ...draft, address: e.target.value })} /></label>
        {draft.type === 'local' && <label>Arguments, one per line <textarea className="field field-sm" rows={2} value={draft.args} onChange={(e) => change({ ...draft, args: e.target.value })} /></label>}
        <label>{draft.type === 'local' ? 'Environment references' : 'Header references'}
          <textarea className="field field-sm" rows={2} value={draft.env} onChange={(e) => change({ ...draft, env: e.target.value })} placeholder={draft.type === 'local' ? 'API_TOKEN=MY_MCP_TOKEN' : 'Authorization=MY_MCP_AUTH_HEADER'} />
        </label>
        <div className="mcp-actions">
          <button type="submit" className="btn btn-xs btn-primary">Save server</button>
          <button type="button" className="btn btn-xs" onClick={onCancel}>Cancel</button>
        </div>
      </fieldset>
    </form>
  )
}
