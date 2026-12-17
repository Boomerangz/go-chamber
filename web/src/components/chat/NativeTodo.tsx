import { useState } from 'react'
import type { TodoItem } from '../../lib/api'

export function NativeTodo({ todos }: { todos?: TodoItem[] }) {
  const [expanded, setExpanded] = useState(false)
  if (!todos || todos.length === 0) return null

  const completed = todos.filter((t) => t.status === 'completed').length
  const current = todos.find((t) => t.status === 'in_progress') ?? todos.find((t) => t.status === 'pending')

  return (
    <section className="native-todo-strip" aria-label="Session todo list">
      <div className="native-todo-header">
        <button
          type="button"
          className="btn btn-xs"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
        >
          Todos {completed}/{todos.length}
        </button>
        {!expanded && current && (
          <span className="native-todo-current">
            {current.status === 'in_progress' ? '[-] ' : '[ ] '}
            {current.content}
          </span>
        )}
      </div>
      {expanded && (
        <ul className="native-todo-list">
          {todos.map((item) => {
            const mark = item.status === 'completed' ? '[x]' : item.status === 'in_progress' ? '[-]' : '[ ]'
            return (
              <li key={item.content} className={`native-todo-item native-todo-${item.status}`}>
                <code>{mark}</code> <span>{item.content}</span>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
