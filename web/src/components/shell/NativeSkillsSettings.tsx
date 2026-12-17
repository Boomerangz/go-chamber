import { useEffect, useState } from 'react'
import { listNativeSkills, type NativeSkill } from '../../lib/api'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

export default function NativeSkillsSettings() {
  const activeSessionId = useSessionStore((state) => state.activeId)
  const [skills, setSkills] = useState<NativeSkill[]>([])
  const [project, setProject] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    void listNativeSkills(activeSessionId ? { session: activeSessionId } : undefined, controller.signal).then((res) => {
      if (controller.signal.aborted) return
      setSkills(res.skills)
      setProject(res.project)
      setLoaded(true)
    }, (err: unknown) => {
      if (!controller.signal.aborted) setError(describeError(err))
    })
    return () => controller.abort()
  }, [activeSessionId])

  return (
    <section aria-label="Native skills" data-setting="skills" tabIndex={-1}>
      <h3 className="settings-group-title">Native skills</h3>
      <p className="settings-note">
        Read-only catalog from <code>.agents/skills/&lt;name&gt;/SKILL.md</code>, <code>.claude/skills</code>, <code>.codex/skills</code>, and user home directories{project ? ` (${project})` : ''}.
      </p>
      {error && <p role="alert">{error}</p>}
      {loaded && skills.length === 0 && !error && (
        <p className="settings-empty">No skills found. Add a <code>SKILL.md</code> file in <code>.agents/skills/&lt;name&gt;/</code> or <code>~/.agents/skills/&lt;name&gt;/</code>.</p>
      )}
      {skills.length > 0 && (
        <ul className="settings-list">
          {skills.map((skill) => (
            <li key={skill.name} className="settings-list-item">
              <div className="settings-list-main">
                <strong>/{skill.name}</strong>
                <span className="settings-badge">{skill.scope} · {skill.source}</span>
                {skill.description && <p>{skill.description}</p>}
                <small>{skill.path} ({skill.bodySize} B)</small>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
