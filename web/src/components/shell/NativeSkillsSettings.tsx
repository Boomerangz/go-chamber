import { useEffect, useState, type FormEvent } from 'react'
import * as api from '../../lib/api'
import { forgetAllCommands } from '../../lib/complete'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

interface SkillDraft {
  fixed: boolean
  scope: 'project' | 'user'
  name: string
  description: string
  body: string
}

type Filter = 'all' | 'project' | 'user' | 'enabled'

export default function NativeSkillsSettings() {
  const activeSessionId = useSessionStore((state) => state.activeId)
  const location = activeSessionId ? { session: activeSessionId } : undefined
  const [skills, setSkills] = useState<api.NativeSkill[]>([])
  const [project, setProject] = useState('')
  const [priority, setPriority] = useState<string[]>(['project/.agents', 'project/.claude', 'project/.codex', 'user'])
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [viewing, setViewing] = useState<api.NativeSkillDetail | null>(null)
  const [draft, setDraft] = useState<SkillDraft | null>(null)
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null)
  const [reload, setReload] = useState(0)
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [toggleScope, setToggleScope] = useState<'personal' | 'project'>('personal')

  useEffect(() => {
    const controller = new AbortController()
    void api.listNativeSkills(activeSessionId ? { session: activeSessionId } : undefined, controller.signal).then((res) => {
      if (controller.signal.aborted) return
      setSkills(res.skills)
      setProject(res.project)
      if (!res.project && toggleScope === 'project') setToggleScope('personal')
      if (res.priorityOrder?.length) setPriority(res.priorityOrder)
      setLoaded(true)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
    // toggleScope only adjusts the default tab after load, not when to re-fetch.
  }, [activeSessionId, reload]) // eslint-disable-line react-hooks/exhaustive-deps

  const openDetail = async (skill: api.NativeSkill, edit: boolean) => {
    setBusy(true)
    setError('')
    try {
      const detail = await api.getNativeSkill(skill.name, location)
      if (edit && detail.skill.editable) {
        setViewing(null)
        setDraft({
          fixed: true,
          scope: detail.skill.scope,
          name: detail.skill.name,
          description: detail.skill.description ?? '',
          body: detail.body,
        })
      } else {
        setDraft(null)
        setViewing(detail)
      }
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const toggleEnabled = async (skill: api.NativeSkill, nextEnabled: boolean | null, scopeOverride?: 'personal' | 'project') => {
    const effectiveScope = scopeOverride ?? (project ? toggleScope : 'personal')
    const prevSkills = skills
    setSkills((cur) => cur.map((sk) => {
      if (sk.name !== skill.name) return sk
      if (effectiveScope === 'project') {
        const personalOn = sk.personalEnabled ?? sk.enabled !== false
        return {
          ...sk,
          projectOverride: nextEnabled ?? undefined,
          enabled: nextEnabled ?? personalOn,
        }
      }
      const nextPersonal = nextEnabled ?? true
      return {
        ...sk,
        personalEnabled: nextPersonal,
        enabled: sk.projectOverride ?? nextPersonal,
      }
    }))
    setBusy(true)
    setError('')
    try {
      const res = effectiveScope === 'project'
        ? await api.setNativeSkillEnabled(skill.name, nextEnabled, location, 'project')
        : await api.setNativeSkillEnabled(skill.name, nextEnabled, location)
      setSkills(res.skills)
      forgetAllCommands()
    } catch (err) {
      setSkills(prevSkills)
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const saveDraft = async (e: FormEvent) => {
    e.preventDefault()
    if (!draft) return
    setBusy(true)
    setError('')
    try {
      await api.saveNativeSkill(
        draft.scope,
        draft.name.trim(),
        { description: draft.description.trim(), body: draft.body },
        location,
      )
      setDraft(null)
      forgetAllCommands()
      setReload((n) => n + 1)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const removeSkill = async (skill: api.NativeSkill) => {
    setBusy(true)
    setError('')
    try {
      await api.deleteNativeSkill(skill.scope, skill.name, location)
      setConfirmDelete(null)
      if (viewing?.skill.name === skill.name) setViewing(null)
      forgetAllCommands()
      setReload((n) => n + 1)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const normalizedQuery = query.trim().toLowerCase()
  const filtered = skills.filter((skill) => {
    if (filter === 'project' && skill.scope !== 'project') return false
    if (filter === 'user' && skill.scope !== 'user') return false
    if (filter === 'enabled' && skill.enabled === false) return false
    if (!normalizedQuery) return true
    return skill.name.toLowerCase().includes(normalizedQuery) || (skill.description ?? '').toLowerCase().includes(normalizedQuery)
  })

  return (
    <section aria-label="Native skills" data-setting="skills" tabIndex={-1}>
      <div className="native-section-head">
        <div>
          <h4 className="section-title">Native skills</h4>
          <p className="settings-detail">
            Manage <code>SKILL.md</code> skills{project ? <> ({project})</> : ''}. Priority: <code>{priority.join(' > ')}</code>.
          </p>
        </div>
        {!draft && (
          <button
            type="button"
            className="btn btn-xs btn-primary"
            disabled={busy}
            onClick={() => {
              setViewing(null)
              setDraft({ fixed: false, scope: project ? 'project' : 'user', name: '', description: '', body: '' })
            }}
          >
            New skill
          </button>
        )}
      </div>

      {skills.length > 0 && (
        <div className="native-filter-bar">
          <input
            type="search"
            className="field field-sm"
            aria-label="Filter skills"
            placeholder="Search skills…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <div className="segmented" role="radiogroup" aria-label="Skill filter">
            {([['all', 'All'], ['project', 'Project'], ['user', 'User'], ['enabled', 'Enabled']] as const).map(([val, label]) => (
              <button key={val} type="button" role="radio" aria-checked={filter === val} onClick={() => setFilter(val)}>{label}</button>
            ))}
          </div>
          {project && (
            <div className="segmented" role="radiogroup" aria-label="Skill toggle scope">
              <button type="button" role="radio" aria-checked={toggleScope === 'personal'} onClick={() => setToggleScope('personal')}>Personal</button>
              <button type="button" role="radio" aria-checked={toggleScope === 'project'} onClick={() => setToggleScope('project')}>Project</button>
            </div>
          )}
        </div>
      )}

      {error && <p role="alert" className="settings-error">{error}</p>}
      {loaded && skills.length === 0 && !error && !draft && (
        <p className="settings-detail">No skills found. Create a skill above or add a <code>SKILL.md</code> file in <code>.agents/skills/&lt;name&gt;/</code>.</p>
      )}
      {skills.length > 0 && filtered.length === 0 && (
        <p className="settings-detail">No skills match the current filter.</p>
      )}
      {filtered.length > 0 && (
        <div className="native-entity-list">
          {filtered.map((skill) => {
            const effectiveEnabled = skill.enabled !== false
            const personalEnabled = skill.personalEnabled ?? effectiveEnabled
            const checked = toggleScope === 'project' && project ? effectiveEnabled : personalEnabled
            const hasProjectOverride = skill.projectOverride !== undefined
            const editable = skill.editable ?? skill.source === 'agents'
            const key = `${skill.scope}:${skill.source}:${skill.name}`
            return (
              <div key={key} className="native-entity-card">
                <div className="native-entity-top">
                  <div className="native-entity-meta">
                    <div className="native-entity-title">
                      <strong>/{skill.name}</strong>
                      <span className="settings-badge">{skill.scope} · {skill.source} · {effectiveEnabled ? 'enabled' : 'disabled'}</span>
                      {hasProjectOverride && <span className="settings-badge">project override</span>}
                    </div>
                    {skill.description && <p className="settings-detail">{skill.description}</p>}
                    <small className="settings-detail">{skill.path} ({skill.bodySize} B)</small>
                  </div>
                  <input
                    type="checkbox"
                    className="settings-switch"
                    aria-label={`${checked ? 'Disable' : 'Enable'} skill ${skill.name}`}
                    checked={checked}
                    disabled={busy}
                    onChange={(e) => void toggleEnabled(skill, e.target.checked)}
                  />
                </div>
                <div className="chat-defaults-actions">
                  <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void openDetail(skill, false)}>
                    View SKILL.md
                  </button>
                  {editable && (
                    <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void openDetail(skill, true)}>
                      Edit skill
                    </button>
                  )}
                  {project && hasProjectOverride && (
                    <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void toggleEnabled(skill, null, 'project')}>
                      Reset project override
                    </button>
                  )}
                  {editable && confirmDelete !== key && (
                    <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setConfirmDelete(key)}>
                      Delete skill
                    </button>
                  )}
                  {editable && confirmDelete === key && (
                    <>
                      <button type="button" className="btn btn-xs btn-danger" disabled={busy} onClick={() => void removeSkill(skill)}>
                        Confirm delete
                      </button>
                      <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setConfirmDelete(null)}>
                        Cancel
                      </button>
                    </>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      )}

      {viewing && (
        <div className="permission-rule" role="region" aria-label={`SKILL.md preview for ${viewing.skill.name}`}>
          <p><strong>/{viewing.skill.name}</strong> · <code>{viewing.skill.path}</code></p>
          <pre className="request-input">{viewing.content}</pre>
          <button type="button" className="btn btn-xs" onClick={() => setViewing(null)}>Close preview</button>
        </div>
      )}

      {draft && (
        <form aria-label="Skill editor" className="chat-defaults-form permission-rule" onSubmit={(e) => void saveDraft(e)}>
          <label className="settings-row">
            Skill name
            <input
              className="field"
              aria-label="Skill name"
              required
              pattern="[a-z0-9]+(-[a-z0-9]+)*"
              readOnly={draft.fixed}
              disabled={busy}
              value={draft.name}
              placeholder="deploy-check"
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </label>
          <label className="settings-row">
            Scope
            <select
              className="field"
              aria-label="Skill scope"
              disabled={busy || draft.fixed}
              value={draft.scope}
              onChange={(e) => setDraft({ ...draft, scope: e.target.value as 'project' | 'user' })}
            >
              <option value="user">User (~/.agents/skills)</option>
              {project && <option value="project">Project (.agents/skills)</option>}
            </select>
          </label>
          <label className="settings-row">
            Description
            <input
              className="field"
              aria-label="Skill description"
              disabled={busy}
              value={draft.description}
              placeholder="Short description shown in / menu"
              onChange={(e) => setDraft({ ...draft, description: e.target.value })}
            />
          </label>
          <label className="settings-row">
            Instructions (Markdown)
            <textarea
              className="field"
              aria-label="Skill instructions"
              rows={6}
              required
              disabled={busy}
              value={draft.body}
              placeholder="Step-by-step instructions for the agent…"
              onChange={(e) => setDraft({ ...draft, body: e.target.value })}
            />
          </label>
          <div className="chat-defaults-actions">
            <button type="submit" className="btn btn-xs btn-primary" disabled={busy}>Save skill</button>
            <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setDraft(null)}>Cancel</button>
          </div>
        </form>
      )}
    </section>
  )
}
