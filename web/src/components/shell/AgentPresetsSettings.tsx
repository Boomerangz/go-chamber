import { useEffect, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { useSessionStore } from '../../stores/session'
import { describeError } from '../../stores/notices'
import HookListEditor from './HookListEditor'

interface Draft {
  editing: boolean
  id: string
  name: string
  description: string
  instructions: string
  toolSets: string[]
  excludeTools: string
  commands: api.PresetCommand[]
  hooks: api.PresetHook[]
  scope: api.AgentPresetScope
}

const emptyDraft: Draft = {
  editing: false, id: '', name: '', description: '', instructions: '',
  toolSets: ['default'], excludeTools: '', commands: [], hooks: [], scope: 'personal',
}

function draftFrom(entry: api.AgentPresetEntry): Draft {
  return {
    editing: true, id: entry.id, name: entry.name, description: entry.description ?? '',
    instructions: entry.instructions ?? '', toolSets: entry.toolSets ?? [],
    excludeTools: (entry.excludeTools ?? []).join('\n'),
    commands: (entry.commands ?? []).map((command) => ({ ...command })),
    hooks: (entry.hooks ?? []).map((hook) => ({ ...hook, args: hook.args ? [...hook.args] : undefined, tools: hook.tools ? [...hook.tools] : undefined })),
    scope: entry.scope === 'project' ? 'project' : 'personal',
  }
}

function splitTools(value: string): string[] {
  return value.split(/[\n,]+/).map((name) => name.trim()).filter(Boolean)
}

export default function AgentPresetsSettings() {
  const session = useSessionStore((s) => s.activeId)
  const [list, setList] = useState<api.AgentPresetList | null>(null)
  const [catalog, setCatalog] = useState<api.ToolSetsCatalog | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  const [draft, setDraft] = useState<Draft | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    const location = session ? { session } : undefined
    Promise.all([
      api.listAgentPresets(location, controller.signal),
      api.getToolSets(controller.signal),
    ]).then(
      ([presets, toolSets]) => {
        if (controller.signal.aborted) return
        setList(presets)
        setCatalog(toolSets)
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

  const location = session ? { session } : undefined

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!draft || !list || saving) return
    setError('')
    const hooks: api.PresetHook[] = draft.hooks
      .map((hook) => ({
        id: hook.id?.trim() || undefined,
        name: hook.name?.trim() || undefined,
        event: hook.event,
        command: hook.command.trim(),
        args: hook.args?.length ? hook.args : undefined,
        timeoutSeconds: hook.timeoutSeconds || undefined,
        tools: hook.tools?.length ? hook.tools : undefined,
        enabled: hook.enabled === false ? false : undefined,
      }))
      .filter((hook) => hook.command)
    const preset: api.AgentPreset = {
      id: draft.id.trim(),
      name: draft.name.trim(),
      description: draft.description.trim() || undefined,
      agent: 'native',
      instructions: draft.instructions || undefined,
      toolSets: draft.toolSets,
      excludeTools: splitTools(draft.excludeTools),
      commands: draft.commands.map((command) => ({
        name: command.name.trim(),
        description: command.description?.trim() || undefined,
        argumentHint: command.argumentHint?.trim() || undefined,
        prompt: command.prompt,
      })).filter((command) => command.name && command.prompt),
      hooks,
    }
    if (draft.scope === 'project' && !list.project) {
      setError('Project presets need an open session folder.')
      return
    }
    setSaving(true)
    try {
      const result = await api.saveAgentPreset(draft.scope, preset, location)
      setList(result)
      setDraft(null)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const remove = async (entry: api.AgentPresetEntry) => {
    if (entry.builtIn || entry.scope === 'builtin') return
    setSaving(true)
    setError('')
    try {
      setList(await api.removeAgentPreset(entry.scope, entry.id, location))
      if (draft?.editing && draft.id === entry.id) setDraft(null)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  const changeCommand = (index: number, patch: Partial<api.PresetCommand>) => {
    if (!draft) return
    setDraft({
      ...draft,
      commands: draft.commands.map((command, i) => i === index ? { ...command, ...patch } : command),
    })
  }

  const toggleToolSet = (name: string, checked: boolean) => {
    if (!draft) return
    setDraft({
      ...draft,
      toolSets: checked ? [...new Set([...draft.toolSets, name])] : draft.toolSets.filter((item) => item !== name),
    })
  }

  if (loading) {
    return <section aria-label="Agent presets" className="agent-presets" data-setting="agent-presets" tabIndex={-1}>
      <p className="settings-label" role="status">Loading agent presets…</p>
    </section>
  }
  if (!list || !catalog) {
    return <section aria-label="Agent presets" className="agent-presets" data-setting="agent-presets" tabIndex={-1}>
      <div role="alert">{error} <button type="button" className="btn btn-xs" onClick={() => { setLoading(true); setRetry(retry + 1) }}>Retry</button></div>
    </section>
  }

  return (
    <section aria-label="Agent presets" className="agent-presets" data-setting="agent-presets" tabIndex={-1}>
      {list.project && <p className="settings-label mcp-project">Project <code>{list.project}</code></p>}
      {list.presets.map((entry) => (
        <div className="agent-preset" key={`${entry.scope}:${entry.id}`} role="group" aria-label={`${entry.name}, ${entry.scope}`}>
          <div className="agent-preset-head">
            <strong>{entry.name}</strong>
            <span className="settings-label">{entry.scope} · {entry.id}</span>
            {entry.builtIn && <span className="settings-label">read-only</span>}
          </div>
          {entry.description && <span className="settings-label">{entry.description}</span>}
          <span className="settings-label">
            Tools: {(entry.toolSets ?? []).join(', ') || 'default'}
            {entry.excludeTools?.length ? ` · except ${entry.excludeTools.join(', ')}` : ''}
            {entry.commands?.length ? ` · ${entry.commands.length} command${entry.commands.length === 1 ? '' : 's'}` : ''}
            {entry.hooks?.length ? ` · ${entry.hooks.length} hook${entry.hooks.length === 1 ? '' : 's'}` : ''}
          </span>
          {!entry.builtIn && (
            <div className="agent-presets-actions">
              <button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft(draftFrom(entry)); setError('') }}>Edit</button>
              <button type="button" className="btn btn-xs" disabled={saving} onClick={() => void remove(entry)}>Delete</button>
            </div>
          )}
        </div>
      ))}
      {error && !draft && <p role="alert">{error}</p>}
      {draft ? (
        <form className="agent-presets-form" aria-label={draft.editing ? `Edit ${draft.id}` : 'New agent preset'} onSubmit={(event) => void save(event)}>
          <fieldset disabled={saving}>
            <label>Preset id
              <input className="field field-sm" required readOnly={draft.editing} pattern={'[a-z0-9_\\-]{1,32}'}
                value={draft.id} onChange={(event) => setDraft({ ...draft, id: event.target.value })} />
            </label>
            <label>Name
              <input className="field field-sm" required maxLength={80} value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
            </label>
            <label>Description
              <input className="field field-sm" value={draft.description} onChange={(event) => setDraft({ ...draft, description: event.target.value })} />
            </label>
            <label>Scope
              <select className="field field-sm" value={draft.scope} onChange={(event) => setDraft({ ...draft, scope: event.target.value as api.AgentPresetScope })}>
                <option value="personal">Personal</option>
                <option value="project" disabled={!list.project}>Project{list.project ? '' : ' (open a project session or folder)'}</option>
              </select>
            </label>
            <label>Persona / instructions
              <textarea className="field field-sm" rows={4} value={draft.instructions} onChange={(event) => setDraft({ ...draft, instructions: event.target.value })} />
            </label>
            <div role="group" aria-label="Tool sets">
              {catalog.sets.map((set) => (
                <label className="settings-check" key={set.name}>
                  <input type="checkbox" checked={draft.toolSets.includes(set.name)} onChange={(event) => toggleToolSet(set.name, event.target.checked)} />
                  <span><strong>{set.name}</strong>{set.description ? ` — ${set.description}` : ''}</span>
                </label>
              ))}
            </div>
            <label>Exclude tools, one per line
              <textarea className="field field-sm" rows={2} value={draft.excludeTools} placeholder="write&#10;bash" onChange={(event) => setDraft({ ...draft, excludeTools: event.target.value })} />
            </label>
            <div className="agent-preset-commands">
              <span className="settings-label">Prompt commands</span>
              {draft.commands.map((command, index) => (
                <div className="agent-preset-command" key={index}>
                  <input className="field field-sm" aria-label={`Command ${index + 1} name`} placeholder="name" required value={command.name} onChange={(event) => changeCommand(index, { name: event.target.value })} />
                  <input className="field field-sm" aria-label={`Command ${index + 1} description`} placeholder="description" value={command.description ?? ''} onChange={(event) => changeCommand(index, { description: event.target.value })} />
                  <input className="field field-sm" aria-label={`Command ${index + 1} argument hint`} placeholder="argument hint" value={command.argumentHint ?? ''} onChange={(event) => changeCommand(index, { argumentHint: event.target.value })} />
                  <textarea className="field field-sm" rows={2} aria-label={`Command ${index + 1} prompt`} placeholder="prompt ($ARGUMENTS is replaced)" required value={command.prompt} onChange={(event) => changeCommand(index, { prompt: event.target.value })} />
                  <div className="agent-presets-actions">
                    <button type="button" className="btn btn-xs" onClick={() => setDraft({ ...draft, commands: draft.commands.filter((_, i) => i !== index) })}>Remove command</button>
                  </div>
                </div>
              ))}
              <div><button type="button" className="btn btn-xs" onClick={() => setDraft({ ...draft, commands: [...draft.commands, { name: '', prompt: '' }] })}>Add command</button></div>
            </div>
            <HookListEditor
              hooks={draft.hooks}
              onChange={(nextHooks) => setDraft({ ...draft, hooks: nextHooks })}
              disabled={saving}
              location={location}
            />
            <p className="settings-label">Hooks run local commands with the session folder as cwd. Only configure trusted commands; they can run arbitrary code.</p>
            <div className="agent-presets-actions">
              <button type="submit" className="btn btn-xs btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save preset'}</button>
              <button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft(null); setError('') }}>Cancel</button>
            </div>
          </fieldset>
        </form>
      ) : (
        <div><button type="button" className="btn btn-xs" disabled={saving} onClick={() => { setDraft({ ...emptyDraft }); setError('') }}>Add preset</button></div>
      )}
      {error && draft && <p role="alert">{error}</p>}
    </section>
  )
}
