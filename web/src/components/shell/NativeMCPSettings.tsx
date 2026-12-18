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
  return { fixed: true, scope, name: server.name, enabled: server.enabled, type: server.url ? 'remote' : 'local',
    address: server.url ?? server.command ?? '', args: (server.args ?? []).join('\n'), env }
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
  const [expanded, setExpanded] = useState(false)
  return (
    <section aria-label="MCP settings" className="settings-mcp">
      <h4 className="section-title">
        <button type="button" className="btn btn-xs" data-setting="mcp" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>MCP servers</button>
      </h4>
      {expanded && <ServerSettings key={id ?? ''} id={id} />}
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

  const mutate = async (op: Promise<api.NativeMCPSettings>, close = false) => {
    setSaving(true)
    setError('')
    try {
      setState(await op)
      if (close) setDraft(null)
    } catch (err) {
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

  if (loading) return <p className="settings-label" role="status">Loading MCP servers…</p>
  if (!state) {
    return <div role="alert">{error} <button type="button" className="btn btn-xs" onClick={() => { setLoading(true); setRetry(retry + 1) }}>Retry</button></div>
  }
  return (
    <>
      {state.project && <p className="settings-label mcp-project">Project <code>{state.project}</code></p>}
      {!state.servers.length && <p className="settings-label">No MCP servers configured</p>}
      {state.servers.map((server) => {
        const scope = server.scope
        const oauthConnected = Boolean(state.oauthConnected?.[`${scope}:${server.name}`])
        return (
          <div className="mcp-server" key={`${scope}:${server.name}`} aria-label={`${server.name}, ${scope}`} role="group">
            <div>
              <strong>{server.name}</strong>{' '}
              <span className="settings-label">
                {scope} · {server.enabled ? 'enabled' : 'disabled'}
                {server.url ? (oauthConnected ? ' · OAuth connected' : '') : ''}
              </span>
            </div>
            <code className="mcp-address">{server.url ?? server.command}</code>
            {scope !== 'startup' && (
              <div className="mcp-actions">
                <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void mutate(api.saveNativeMCP(id, { ...server, enabled: !server.enabled }))}>{server.enabled ? 'Disable' : 'Enable'}</button>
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
              </div>
            )}
          </div>
        )
      })}
      {error && <p role="alert">{error}</p>}
      {draft ? (
        <ServerForm draft={draft} change={setDraft} project={Boolean(state.project)} saving={saving} onSave={(e) => save(e, draft)} onCancel={() => { setDraft(null); setError('') }} />
      ) : (
        <div><button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft(emptyDraft); setError('') }}>Add MCP server</button></div>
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
