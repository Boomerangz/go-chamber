import { useEffect, useState } from 'react'
import { getTeamBoard, type TeamBoard } from '../../lib/api'

export function NativeTeamPanel({ sessionId, revision }: { sessionId: string; revision?: number }) {
  const [board, setBoard] = useState<TeamBoard | null>(null)
  const [expanded, setExpanded] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    void getTeamBoard(sessionId)
      .then((data) => {
        if (!active) return
        setBoard(data)
        setError('')
      })
      .catch((err: unknown) => {
        if (!active) return
        setError(err instanceof Error ? err.message : 'Failed to load team board')
      })
    return () => { active = false }
  }, [sessionId, revision])

  const tasks = board?.tasks ?? []
  if (!error && tasks.length === 0) return null

  const done = tasks.filter((t) => t.status === 'completed').length
  const inProgress = tasks.filter((t) => t.status === 'in_progress').length

  return (
    <section className="native-todo-strip native-team-strip" aria-label="Team task board">
      <div className="native-todo-header">
        <button
          type="button"
          className="btn btn-xs"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
        >
          Team board {done}/{tasks.length}{inProgress > 0 ? ` · ${inProgress} active` : ''}
        </button>
        {error && <span role="status">{error}</span>}
      </div>
      {expanded && (
        <ul className="native-todo-list">
          {tasks.map((task) => {
            const mark = task.status === 'completed' ? '[x]' : task.status === 'in_progress' ? '[-]' : task.blocked ? '[!]' : '[ ]'
            return (
              <li key={task.id} className={`native-todo-item native-todo-${task.status}`}>
                <code>{mark}</code>{' '}
                <span><strong>{task.id}</strong> {task.subject}</span>
                {task.ownerName && <span className="muted"> · {task.ownerName}</span>}
                {task.blockedBy && task.blockedBy.length > 0 && (
                  <span className="muted"> · blocked by {task.blockedBy.join(', ')}</span>
                )}
                {task.writeScopeWarnings && task.writeScopeWarnings.length > 0 && (
                  <span className="muted" role="note"> · ⚠ {task.writeScopeWarnings.join('; ')}</span>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
