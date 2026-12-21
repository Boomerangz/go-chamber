import { useEffect, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { HOOK_EVENTS, HookTestOutput, isToolHookEvent, splitToolPatterns } from './HookListEditor'

interface HookDraft {
  editing: boolean
  scope: api.AgentPresetScope
  id: string
  name: string
  event: api.PresetHookEvent
  command: string
  args: string
  timeoutSeconds: number
  tools: string
  enabled: boolean
}

const emptyDraft: HookDraft = {
  editing: false,
  scope: 'personal',
  id: '',
  name: '',
  event: 'tool.before',
  command: '',
  args: '',
  timeoutSeconds: 10,
  tools: '',
  enabled: true,
}

function draftFrom(entry: api.NativeHookEntry): HookDraft {
  return {
    editing: true,
    scope: entry.scope,
    id: entry.id,
    name: entry.name ?? '',
    event: entry.event,
    command: entry.command,
    args: (entry.args ?? []).join('\n'),
    timeoutSeconds: entry.timeoutSeconds || 10,
    tools: (entry.tools ?? []).join(', '),
    enabled: entry.enabled,
  }
}

export default function NativeHooksSettings() {
  const session = useSessionStore((s) => s.activeId)
  const location = session ? { session } : undefined
  const [list, setList] = useState<api.NativeHookList | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  const [draft, setDraft] = useState<HookDraft | null>(null)
  const [testingKey, setTestingKey] = useState<string | null>(null)
  const [testResults, setTestResults] = useState<Record<string, api.NativeHookTestResult>>({})
  const [testTool, setTestTool] = useState('bash')

  useEffect(() => {
    const controller = new AbortController()
    void api.listNativeHooks(session ? { session } : undefined, controller.signal).then(
      (res) => {
        if (controller.signal.aborted) return
        setList(res)
        setError('')
        setLoading(false)
      },
      (err: unknown) => {
        if (controller.signal.aborted) return
        setError(describeError(err))
        setLoading(false)
      },
    )
    return () => controller.abort()
  }, [session, retry])

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!draft || saving) return
    setSaving(true)
    setError('')
    try {
      const hook: api.NativeHook = {
        id: draft.id.trim(),
        name: draft.name.trim() || undefined,
        event: draft.event,
        command: draft.command.trim(),
        args: draft.args === '' ? [] : draft.args.split('\n'),
        timeoutSeconds: draft.timeoutSeconds || 10,
        tools: isToolHookEvent(draft.event) ? splitToolPatterns(draft.tools) : [],
        enabled: draft.enabled,
      }
      const next = await api.saveNativeHook(draft.scope, hook, location)
      setList(next)
      setDraft(null)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const toggle = async (entry: api.NativeHookEntry, enabled: boolean) => {
    const prev = list
    if (list) {
      setList({
        ...list,
        hooks: list.hooks.map((h) => (h.scope === entry.scope && h.id === entry.id ? { ...h, enabled } : h)),
      })
    }
    setSaving(true)
    setError('')
    try {
      const next = await api.saveNativeHook(entry.scope, { ...entry, enabled }, location)
      setList(next)
    } catch (err) {
      setList(prev)
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const remove = async (entry: api.NativeHookEntry) => {
    setSaving(true)
    setError('')
    try {
      const next = await api.removeNativeHook(entry.scope, entry.id, location)
      setList(next)
      if (draft?.editing && draft.id === entry.id && draft.scope === entry.scope) setDraft(null)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const runTest = async (key: string, hook: api.PresetHook) => {
    setTestingKey(key)
    setError('')
    try {
      const res = await api.testNativeHook(hook, testTool.trim() || 'bash', location)
      setTestResults((prev) => ({ ...prev, [key]: res }))
    } catch (err) {
      setError(describeError(err))
    } finally {
      setTestingKey(null)
    }
  }

  if (loading) {
    return (
      <section aria-label="Native hooks" data-setting="native-hooks" tabIndex={-1}>
        <p className="settings-detail" role="status">Loading Native hooks…</p>
      </section>
    )
  }

  if (!list) {
    return (
      <section aria-label="Native hooks" data-setting="native-hooks" tabIndex={-1}>
        <div role="alert">{error} <button type="button" className="btn btn-xs" onClick={() => { setLoading(true); setRetry((r) => r + 1) }}>Retry</button></div>
      </section>
    )
  }

  return (
    <section aria-label="Native hooks" data-setting="native-hooks" tabIndex={-1}>
      <div className="native-section-head">
        <div>
          <h4 className="section-title">Command hooks</h4>
          <p className="settings-detail">
            Run local commands on Native lifecycle events without needing a custom preset.
            {list.project ? <> Active project: <code>{list.project}</code>.</> : null}
          </p>
        </div>
        {!draft && (
          <button
            type="button"
            className="btn btn-xs btn-primary"
            disabled={saving}
            onClick={() => { setDraft({ ...emptyDraft }); setError('') }}
          >
            Add hook
          </button>
        )}
      </div>

      {list.hooks.length === 0 && !draft && (
        <p className="settings-detail">No standalone hooks configured yet.</p>
      )}

      {list.hooks.length > 0 && (
        <div className="native-entity-list">
          {list.hooks.map((entry) => {
            const key = `${entry.scope}:${entry.id}`
            const res = testResults[key]
            return (
              <div className="native-entity-card" key={key} role="group" aria-label={`${entry.name || entry.id}, ${entry.scope}`}>
                <div className="native-entity-top">
                  <div className="native-entity-meta">
                    <div className="native-entity-title">
                      <strong>{entry.name || entry.id}</strong>
                      <span className="settings-badge">{entry.scope}</span>
                      <span className="settings-badge">{entry.event}</span>
                      {entry.tools?.length ? <span className="settings-badge">tools: {entry.tools.join(', ')}</span> : null}
                    </div>
                    <code className="mcp-address">{entry.command}{entry.args?.length ? ` ${entry.args.join(' ')}` : ''}</code>
                  </div>
                  <input
                    type="checkbox"
                    className="settings-switch"
                    aria-label={`Enable hook ${entry.name || entry.id}`}
                    checked={entry.enabled}
                    disabled={saving}
                    onChange={(e) => void toggle(entry, e.target.checked)}
                  />
                </div>
                <div className="agent-presets-actions">
                  <button
                    type="button"
                    className="btn btn-xs"
                    disabled={saving || testingKey === key}
                    onClick={() => void runTest(key, {
                      id: entry.id,
                      name: entry.name,
                      event: entry.event,
                      command: entry.command,
                      args: entry.args,
                      timeoutSeconds: entry.timeoutSeconds,
                      tools: entry.tools,
                    })}
                  >
                    {testingKey === key ? 'Testing…' : 'Test hook'}
                  </button>
                  <button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft(draftFrom(entry)); setError('') }}>
                    Edit
                  </button>
                  <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void remove(entry)}>
                    Delete
                  </button>
                </div>
                {res && <HookTestOutput result={res} />}
              </div>
            )
          })}
        </div>
      )}

      {draft && (
        <form className="agent-presets-form hook-editor-form" aria-label={draft.editing ? `Edit hook ${draft.id}` : 'New native hook'} onSubmit={(e) => void save(e)}>
          <fieldset disabled={saving}>
            <div className="hook-form-grid">
              <label>Hook id
                <input
                  className="field field-sm"
                  required
                  readOnly={draft.editing}
                  pattern="[a-z0-9_\-]{1,32}"
                  placeholder="lint-guard"
                  value={draft.id}
                  onChange={(e) => setDraft({ ...draft, id: e.target.value })}
                />
              </label>
              <label>Name
                <input
                  className="field field-sm"
                  maxLength={80}
                  placeholder="Lint guard"
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                />
              </label>
              <label>Scope
                <select
                  className="field field-sm"
                  disabled={draft.editing}
                  value={draft.scope}
                  onChange={(e) => setDraft({ ...draft, scope: e.target.value as api.AgentPresetScope })}
                >
                  <option value="personal">Personal</option>
                  <option value="project" disabled={!list.project}>Project{list.project ? '' : ' (open a project session)'}</option>
                </select>
              </label>
              <label>Event
                <select
                  className="field field-sm"
                  value={draft.event}
                  onChange={(e) => setDraft({ ...draft, event: e.target.value as api.PresetHookEvent })}
                >
                  {HOOK_EVENTS.map((ev) => <option key={ev.value} value={ev.value}>{ev.label}</option>)}
                </select>
              </label>
            </div>
            <div className="hook-form-grid">
              <label>Command
                <input
                  className="field field-sm"
                  required
                  placeholder="/usr/local/bin/my-hook"
                  value={draft.command}
                  onChange={(e) => setDraft({ ...draft, command: e.target.value })}
                />
              </label>
              <label>Timeout (seconds, 1–60)
                <input
                  className="field field-sm"
                  type="number"
                  min={1}
                  max={60}
                  value={draft.timeoutSeconds}
                  onChange={(e) => setDraft({ ...draft, timeoutSeconds: Number(e.target.value) || 10 })}
                />
              </label>
            </div>
            <label>Arguments (one per line)
              <textarea
                className="field field-sm"
                rows={2}
                value={draft.args}
                onChange={(e) => setDraft({ ...draft, args: e.target.value })}
              />
            </label>
            {isToolHookEvent(draft.event) && (
              <label>Tool filter (comma-separated glob patterns, e.g. bash, edit, mcp_*)
                <input
                  className="field field-sm"
                  placeholder="Leave empty to match all tools"
                  value={draft.tools}
                  onChange={(e) => setDraft({ ...draft, tools: e.target.value })}
                />
              </label>
            )}
            <label className="settings-row settings-toggle-row">
              <span className="settings-label">Enabled</span>
              <input
                type="checkbox"
                className="settings-switch"
                checked={draft.enabled}
                onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })}
              />
            </label>
            {isToolHookEvent(draft.event) && (
              <label>Test tool name
                <input
                  className="field field-sm"
                  value={testTool}
                  onChange={(e) => setTestTool(e.target.value)}
                  placeholder="bash"
                />
              </label>
            )}
            <p className="settings-detail">Hooks run local commands with the session folder as cwd. Only configure trusted commands.</p>
            <div className="agent-presets-actions">
              <button type="submit" className="btn btn-xs btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save hook'}</button>
              <button
                type="button"
                className="btn btn-xs"
                disabled={saving || testingKey === 'draft' || !draft.command.trim()}
                onClick={() => void runTest('draft', {
                  id: draft.id.trim() || undefined,
                  name: draft.name.trim() || undefined,
                  event: draft.event,
                  command: draft.command.trim(),
                  args: draft.args === '' ? [] : draft.args.split('\n'),
                  timeoutSeconds: draft.timeoutSeconds || 10,
                  tools: isToolHookEvent(draft.event) ? splitToolPatterns(draft.tools) : [],
                })}
              >
                {testingKey === 'draft' ? 'Testing…' : 'Test hook'}
              </button>
              <button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft(null); setError('') }}>Cancel</button>
            </div>
            {testResults.draft && <HookTestOutput result={testResults.draft} />}
          </fieldset>
        </form>
      )}

      {error && <p role="alert" className="settings-error">{error}</p>}
    </section>
  )
}
