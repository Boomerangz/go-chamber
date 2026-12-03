import { useEffect, useRef, useState } from 'react'
import {
  deleteScheduledLoop, deleteScheduledTask, getScheduledLoop, listScheduledRuns, listScheduledTasks, runScheduledTask,
  saveScheduledLoop, saveScheduledTask, setScheduledLoopEnabled, syncScheduledLoops,
  type ScheduledLoopDocument, type ScheduledRun, type ScheduledTask, type ScheduledTaskInput,
} from '../../lib/api'
import { usePending } from '../../lib/pending'
import { useLayoutStore } from '../../stores/layout'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import FolderField from '../folders/FolderField'
import ScheduledTaskForm from './ScheduledTaskForm'
import './ScheduledTasks.css'

const statuses: Record<string, string> = { dispatching: 'Starting', queued: 'Queued', started: 'Running', complete: 'Complete', failed: 'Failed', interrupted: 'Interrupted', skipped: 'Skipped', stopped: 'Stopped' }
const cleanupStatuses: Record<string, string> = { waiting: 'Waiting to clean up worktree', removing: 'Removing worktree', removed: 'Worktree removed', retained: 'Worktree retained', failed: 'Worktree cleanup failed' }
const when = (value: string) => new Date(value).toLocaleString()

function nextRunLabel(task: ScheduledTask): string {
  if (task.nextAt) return `Next run ${when(task.nextAt)}`
  if (task.loop?.project && task.loop.fileEnabled && !task.enabled) return 'Needs approval'
  return task.enabled ? 'No upcoming run' : 'Paused'
}

export default function ScheduledTasks({ onClose }: { onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null)
  const [tasks, setTasks] = useState<ScheduledTask[]>()
  const [edit, setEdit] = useState<ScheduledTask | 'new'>()
  const [loopEdit, setLoopEdit] = useState<{ task: ScheduledTask; document: ScheduledLoopDocument }>()
  const [initialProject] = useState(() => {
    const { activeId, sessions } = useSessionStore.getState()
    const session = sessions.find((candidate) => candidate.id === activeId)
    return session && !session.chatWorkspace && !session.folderGone ? session.cwd : ''
  })
  const [project, setProject] = useState(initialProject)
  const [shownTask, showTask] = useState('')
  const [runs, setRuns] = useState<ScheduledRun[]>([])
  const [error, setError] = useState('')

  const refresh = async () => {
    setTasks(await listScheduledTasks())
  }

  useEffect(() => {
    ref.current?.showModal()
    let live = true
    const load = initialProject ? syncScheduledLoops(initialProject) : listScheduledTasks()
    void load.then((value) => { if (live) setTasks(value) }).catch((err) => { if (live) setError(describeError(err)) })
    return () => { live = false }
  }, [initialProject])

  const running = runs.some((run) => run.status === 'started' || run.status === 'dispatching' || run.status === 'queued' ||
    run.cleanupStatus === 'waiting' || run.cleanupStatus === 'removing')
  useEffect(() => {
    if (!shownTask || !running) return
    let live = true
    const timer = setInterval(() => {
      void listScheduledRuns(shownTask).then((value) => { if (live) setRuns(value) }).catch((err) => { if (live) setError(describeError(err)) })
    }, 2000)
    return () => { live = false; clearInterval(timer) }
  }, [running, shownTask])

  const [action, pending] = usePending(async (operation: () => Promise<void>) => {
    setError('')
    try { await operation() } catch (err) { setError(describeError(err)) }
  })

  const openRuns = async (id: string) => {
    const result = await listScheduledRuns(id)
    setRuns(result)
    showTask(id)
  }

  const save = (input: ScheduledTaskInput) => void action(async () => {
    await saveScheduledTask(input, edit && edit !== 'new' ? edit.id : undefined)
    setEdit(undefined)
    await refresh()
  })

  const editTask = (task: ScheduledTask) => {
    if (!task.loop) {
      setLoopEdit(undefined)
      setEdit(task)
      return
    }
    void action(async () => {
      const document = await getScheduledLoop(task.id)
      setEdit(undefined)
      setLoopEdit({ task, document })
    })
  }

  return <dialog ref={ref} className="settings scheduled-tasks" aria-label="Scheduled tasks"
    onCancel={(event) => { event.preventDefault(); if (!pending) onClose() }}>
    <header className="shortcut-head">
      <h2>Scheduled tasks</h2>
      <button type="button" className="btn btn-ghost btn-xs" disabled={pending} onClick={onClose}>Close</button>
    </header>
    <div className="settings-body">
      <form className="scheduled-loop-project" onSubmit={(event) => {
        event.preventDefault()
        void action(async () => { setTasks(await syncScheduledLoops(project.trim())) })
      }}>
        <FolderField label="Loop project folder" placeholder="Project folder for Markdown loops" value={project} disabled={pending} onChange={setProject} />
        <button type="submit" className="btn btn-xs" disabled={pending || !project.trim()}>Sync loops</button>
      </form>
      {!edit && !loopEdit && <button type="button" className="btn btn-primary scheduled-new" disabled={pending} onClick={() => setEdit('new')}>New task</button>}
      {edit && <ScheduledTaskForm key={edit === 'new' ? 'new' : edit.id} task={edit === 'new' ? undefined : edit}
        pending={pending} onSave={save} onCancel={() => setEdit(undefined)} />}
      {loopEdit && <form className="scheduled-form" onSubmit={(event) => {
        event.preventDefault()
        void action(async () => {
          await saveScheduledLoop(loopEdit.task.id, loopEdit.document)
          setLoopEdit(undefined)
          await refresh()
        })
      }}>
        <fieldset disabled={pending}>
          <label className="scheduled-loop-editor"><span>Loop Markdown</span>
            <textarea className="field" rows={12} spellCheck={false} value={loopEdit.document.markdown}
              onChange={(event) => setLoopEdit({ ...loopEdit, document: { ...loopEdit.document, markdown: event.target.value } })} />
          </label>
          <div className="scheduled-actions">
            <button type="submit" className="btn btn-primary">Save loop</button>
            <button type="button" className="btn btn-ghost" onClick={() => setLoopEdit(undefined)}>Cancel</button>
          </div>
        </fieldset>
      </form>}
      {error && <p role="alert">{error} <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void action(refresh)}>Refresh</button></p>}
      {!tasks && !error && <p role="status">Loading tasks…</p>}
      {tasks?.length === 0 && !edit && !loopEdit && <p>No scheduled tasks</p>}
      {!!tasks?.length && <ul className="scheduled-list">
        {tasks.map((task) => <li key={task.id}>
          <h3>{task.name}</h3>
          <p>{nextRunLabel(task)}</p>
          {task.loop && <p className="scheduled-loop-path">{task.loop.path}</p>}
          {task.loop?.issue && <p role="status">Using last valid definition. {task.loop.issue}</p>}
          <div className="scheduled-actions">
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => editTask(task)}>Edit</button>
            {task.loop && <button type="button" className="btn btn-xs" disabled={pending || !!task.loop.issue}
              onClick={() => void action(async () => {
                await setScheduledLoopEnabled(task.id, task.loop!.version, !task.enabled)
                await refresh()
              })}>{task.enabled ? 'Pause' : 'Enable'}</button>}
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void action(async () => {
              const run = await runScheduledTask(task.id, task.loop?.version)
              showTask(task.id)
              setRuns([run])
              await openRuns(task.id)
              await refresh()
            })}>Run now</button>
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void action(() => openRuns(task.id))}>Runs</button>
            <button type="button" className="btn btn-ghost btn-xs" disabled={pending} onClick={() => {
              if (!window.confirm(task.loop ? `Delete the Markdown file for “${task.name}”?` : `Delete the schedule “${task.name}”?`)) return
              void action(async () => {
                if (task.loop) await deleteScheduledLoop(task.id, task.loop.version)
                else await deleteScheduledTask(task.id)
                if (shownTask === task.id) { setRuns([]); showTask('') }
                if (edit !== 'new' && edit?.id === task.id) setEdit(undefined)
                if (loopEdit?.task.id === task.id) setLoopEdit(undefined)
                await refresh()
              })
            }}>Delete</button>
          </div>
          {shownTask === task.id && <ul aria-label="Run history" className="scheduled-runs">
            {runs.length === 0 && <li>No runs yet</li>}
            {runs.map((run) => <li key={run.id}>
              <time dateTime={run.startedAt}>{when(run.startedAt)}</time>
              <span>{statuses[run.status] ?? run.status}</span>
              {run.sessionId && <button type="button" className="btn btn-ghost btn-xs" onClick={() => {
                useLayoutStore.getState().setMode('agents')
                void useSessionStore.getState().selectSession(run.sessionId!)
                onClose()
              }}>Open run</button>}
              {run.error && <p>{run.error}</p>}
              {run.cleanupStatus && <p>{cleanupStatuses[run.cleanupStatus] ?? run.cleanupStatus}</p>}
              {run.cleanupError && <p>{run.cleanupError}</p>}
            </li>)}
          </ul>}
        </li>)}
      </ul>}
    </div>
  </dialog>
}
