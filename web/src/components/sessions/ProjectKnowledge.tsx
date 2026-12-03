import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import {
  deleteProjectEntry, linkProjectPlanSession, listProjectKnowledge, runProjectEntry, saveProjectEntry, setProjectEntryPin,
  type ProjectEntry, type ProjectEntryKind, type ProjectEntryRunOptions, type ProjectEntryTarget, type ProjectKnowledge,
} from '../../lib/api'
import { usePending } from '../../lib/pending'
import { useLayoutStore } from '../../stores/layout'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { loadDefaultGoalBudget, parseGoalBudget } from '../chat/goalDraft'
import { BudgetField } from '../chat/NativeGoal'
import FolderField from '../folders/FolderField'
import Markdown from '../markdown/Markdown'
import './ProjectKnowledge.css'

const tabs: [ProjectEntryKind, string][] = [['note', 'Notes'], ['todo', 'Todos'], ['plan', 'Plans']]
const blank = (kind: ProjectEntryKind): ProjectEntry => ({ id: '', kind, title: '', body: '', done: false, revision: 0, updatedAt: '' })
type NewPlanTarget = Extract<ProjectEntryTarget, 'new' | 'worktree'>

export default function ProjectKnowledgeDialog({ initialFolder, initialEntry, onClose }: { initialFolder: string; initialEntry?: string; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [folder, setFolder] = useState(initialFolder)
  const [typed, setTyped] = useState(initialFolder)
  useEffect(() => { dialog.current?.showModal() }, [])
  return <dialog ref={dialog} className="settings project-knowledge" aria-label="Project knowledge"
    onCancel={(event) => { event.preventDefault(); onClose() }}>
    <header className="shortcut-head">
      <h2>Project knowledge</h2>
      <button type="button" className="btn btn-ghost btn-xs" onClick={onClose}>Close</button>
    </header>
    <div className="settings-body">
      <form className="knowledge-folder" onSubmit={(event) => { event.preventDefault(); setFolder(typed.trim()) }}>
        <FolderField label="Knowledge project folder" placeholder="Project folder" value={typed} onChange={setTyped} />
        <button type="submit" className="btn btn-xs" disabled={!typed.trim()}>Open project</button>
      </form>
      {folder && <KnowledgeEntries key={folder} folder={folder} initialEntry={folder === initialFolder ? initialEntry : undefined} onClose={onClose} />}
    </div>
  </dialog>
}

function KnowledgeEntries({ folder, initialEntry, onClose }: { folder: string; initialEntry?: string; onClose: () => void }) {
  const current = useSessionStore((store) => store.sessions.find((session) => session.id === store.activeId))
  const currentId = current?.agent === 'native' ? current.id : undefined
  const [project, setProject] = useState<ProjectKnowledge>()
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [tab, setTab] = useState<ProjectEntryKind>('note')
  const [query, setQuery] = useState('')
  const [readyOnly, setReadyOnly] = useState(false)
  const [selected, setSelected] = useState(initialEntry ?? '')
  const [draft, setDraft] = useState<ProjectEntry>()
  const [confirm, setConfirm] = useState('')
  const [failedRun, setFailedRun] = useState('')
  const [planRun, setPlanRun] = useState<{ entry: ProjectEntry; target: NewPlanTarget }>()
  const [toggle, setToggle] = useState<{ id: string; done: boolean }>()
  const tabButtons = useRef<HTMLDivElement>(null)
  const importInput = useRef<HTMLInputElement>(null)

  const refresh = async () => setProject(await listProjectKnowledge(folder, currentId))
  const [action, pending] = usePending(async (fn: () => Promise<void>) => {
    setError('')
    setFailedRun('')
    try { await fn() } catch (err) { setError(describeError(err)) }
  })

  useEffect(() => {
    if (pending) return
    const controller = new AbortController()
    let reading = false
    const load = async () => {
      if (reading) return
      reading = true
      try {
        const data = await listProjectKnowledge(folder, currentId, controller.signal)
        if (!controller.signal.aborted) {
          setProject(data)
          setLoadError('')
        }
      } catch (err) {
        if (!controller.signal.aborted) setLoadError(describeError(err))
      } finally {
        reading = false
      }
    }
    void load()
    const timer = setInterval(() => void load(), 4000)
    return () => { controller.abort(); clearInterval(timer) }
  }, [folder, currentId, pending])

  const choose = (kind: ProjectEntryKind) => {
    setTab(kind)
    setSelected('')
    setDraft(undefined)
    setConfirm('')
    setError('')
    setFailedRun('')
  }
  const openEntry = (entry: ProjectEntry) => {
    choose(entry.kind)
    setSelected(entry.id)
  }
  const tabKey = (event: KeyboardEvent<HTMLDivElement>) => {
    const index = tabs.findIndex(([kind]) => kind === tab)
    const next = event.key === 'ArrowRight' ? (index + 1) % tabs.length
      : event.key === 'ArrowLeft' ? (index - 1 + tabs.length) % tabs.length
      : event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : -1
    if (next < 0 || pending) return
    event.preventDefault()
    choose(tabs[next][0])
    tabButtons.current?.querySelectorAll<HTMLButtonElement>('button')[next]?.focus()
  }

  const save = (event: FormEvent, entry: ProjectEntry) => {
    event.preventDefault()
    void action(async () => {
      const updated = await saveProjectEntry(folder, entry)
      setDraft(undefined)
      setSelected(updated.id)
      await refresh()
    })
  }
  const importPlan = (file: File) => void action(async () => {
    if (file.size > 64 * 1024) throw new Error('A plan file can be up to 64 KiB.')
    const markdown = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
    const heading = /^\s*#\s+([^\r\n]+)(?:\r?\n|$)/.exec(markdown)
    const title = heading?.[1].trim() || file.name.replace(/\.[^.]+$/, '')
    const body = heading ? markdown.slice(heading[0].length).trimStart() : markdown
    setSelected('')
    setConfirm('')
    setDraft({ ...blank('plan'), title: [...title].slice(0, 120).join(''), body })
  })
  const setTodoDone = (entry: ProjectEntry, done: boolean) => void action(async () => {
    setToggle({ id: entry.id, done })
    try {
      const updated = await saveProjectEntry(folder, { ...entry, done })
      setProject((value) => value && { ...value, entries: value.entries.map((item) => item.id === updated.id ? updated : item) })
      await refresh()
    } finally {
      setToggle(undefined)
    }
  })
  const openSession = async (id: string, itemId?: string) => {
    useLayoutStore.getState().setMode('agents')
    await useSessionStore.getState().selectSession(id)
    useSessionStore.getState().setPane('chat')
    onClose()
    if (itemId && useSessionStore.getState().activeId === id) {
      useSessionStore.setState({ messageFocus: { sessionId: id, itemId }, olderError: null })
    }
  }
  const run = (entry: ProjectEntry, target: ProjectEntryTarget, options?: ProjectEntryRunOptions) => void action(async () => {
    const result = await runProjectEntry(folder, entry, target, { sessionId: target === 'current' ? currentId : undefined, ...options })
    if (result.error) {
      setPlanRun(undefined)
      setFailedRun(result.sessionId)
      setError(result.error)
      return
    }
    await openSession(result.sessionId)
  })
  const prepareRun = (entry: ProjectEntry, target: NewPlanTarget) => {
    if (entry.kind === 'plan') {
      setError('')
      setPlanRun({ entry, target })
    } else {
      run(entry, target)
    }
  }

  const needle = query.trim().toLocaleLowerCase()
  const all = project?.entries ?? []
  const matching = all.filter((entry) => !needle || `${entry.title}\n${entry.body}`.toLocaleLowerCase().includes(needle))
  const entries = matching.filter((entry) => entry.kind === tab && (tab !== 'todo' || !readyOnly || !entry.done && !entry.blocked))
  const entry = all.find((candidate) => candidate.id === selected)
  const linkedSession = useSessionStore((store) => store.sessions.find((session) => session.id === entry?.sessionId))
  const plan = entry?.planId && all.find((candidate) => candidate.id === entry.planId)
  const waitingFor = entry?.blocked
    ? all.filter((candidate) => entry.dependsOn?.includes(candidate.id) && !candidate.done).map((candidate) => candidate.title)
    : []
  const pinned = entry && project?.pinned.includes(entry.id)
  const canQueue = current?.agent === 'native' && !current.chatWorkspace && !current.folderGone &&
    !current.worktree?.removed && !current.archivedAt

  return <div className="knowledge-content">
    {loadError && <p role="alert">{loadError}</p>}
    {!project && !loadError && <p role="status">Loading project knowledge…</p>}
    {project && <>
      <div className="knowledge-tools">
        <div className="knowledge-tabs" ref={tabButtons} role="tablist" aria-label="Project entries" onKeyDown={tabKey}>
          {tabs.map(([kind, label]) => <button key={kind} id={`knowledge-${kind}`} type="button" role="tab"
            aria-controls="knowledge-entries" aria-selected={tab === kind} tabIndex={tab === kind ? 0 : -1}
            className="btn btn-xs" disabled={pending} onClick={() => choose(kind)}>
            {label}{needle && <span aria-hidden="true"> {matching.filter((item) => item.kind === kind).length}</span>}
          </button>)}
        </div>
        <input type="search" className="field" aria-label="Search project knowledge" placeholder="Search" value={query} onChange={(event) => setQuery(event.target.value)} />
        {tab === 'todo' && <label className="settings-check">
          <input type="checkbox" checked={readyOnly} onChange={(event) => setReadyOnly(event.target.checked)} /> Ready only
        </label>}
        <button type="button" className="btn btn-xs" disabled={pending} onClick={() => { setDraft(blank(tab)); setSelected(''); setConfirm(''); setError('') }}>Add entry</button>
        {tab === 'plan' && <>
          <input ref={importInput} type="file" aria-label="Plan file" hidden accept=".md,.markdown,.txt,text/markdown,text/plain" onChange={(event) => {
            const file = event.target.files?.[0]
            event.target.value = ''
            if (file) importPlan(file)
          }} />
          <button type="button" className="btn btn-xs" disabled={pending} onClick={() => importInput.current?.click()}>Import plan</button>
        </>}
      </div>
      {error && !planRun && <p role="alert">{error} {failedRun && <button type="button" className="btn btn-xs" onClick={() => void openSession(failedRun)}>Open session</button>}</p>}
      <div className="knowledge-workspace" id="knowledge-entries" role="tabpanel" aria-labelledby={`knowledge-${tab}`}>
        <ul className="knowledge-list">
          {entries.map((item) => <li key={item.id} className={selected === item.id ? 'knowledge-active' : undefined}>
            {item.kind === 'todo' && <TodoCheckbox entry={item} done={toggle?.id === item.id ? toggle.done : item.done} disabled={pending} onChange={setTodoDone} />}
            <button type="button" className="btn btn-ghost" disabled={pending}
              onClick={() => openEntry(item)}>{item.title}</button>
            {item.blocked && <small className="settings-label">Blocked</small>}
            {item.fromAgent && <small className="settings-label">From agent</small>}
            {project.pinned.includes(item.id) && <small className="settings-label">In session context</small>}
          </li>)}
          {!entries.length && <li className="settings-label">{needle ? 'No matching entries' : tab === 'todo' && readyOnly ? 'No ready todos' : `No ${tabs.find(([kind]) => kind === tab)?.[1].toLowerCase()} yet`}</li>}
        </ul>
        {draft ? <form className="knowledge-editor" onSubmit={(event) => save(event, draft)}>
          <label>Title<input className="field" required maxLength={120} value={draft.title} disabled={pending}
            onChange={(event) => setDraft({ ...draft, title: event.target.value })} /></label>
          <label>Markdown<textarea className="field" rows={9} maxLength={65536} value={draft.body} disabled={pending}
            onChange={(event) => setDraft({ ...draft, body: event.target.value })} /></label>
          {draft.kind !== 'plan' && <EntryLinks draft={draft} entries={all} disabled={pending} onChange={setDraft} />}
          <div className="chat-defaults-actions">
            <button type="submit" className="btn btn-primary btn-xs" disabled={pending}>Save entry</button>
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => setDraft(undefined)}>Cancel</button>
          </div>
        </form> : entry && <article className="knowledge-entry">
          <h3>{entry.title}</h3>
          {entry.source && <button type="button" className="btn btn-xs knowledge-note-source" disabled={pending}
            onClick={() => {
              const source = entry.source!
              void action(() => openSession(source.sessionId, source.itemId))
            }}>From chat</button>}
          {entry.kind === 'plan' && <PlanProgress body={entry.body} />}
          {plan && <p className="settings-label">Plan <button type="button" className="btn btn-ghost btn-xs"
            disabled={pending} onClick={() => openEntry(plan)}>{plan.title}</button></p>}
          {waitingFor.length > 0 && <p className="settings-label">Waiting for {waitingFor.join(', ')}</p>}
          {entry.body && <Markdown text={entry.body} />}
          {entry.kind === 'plan' && <PlanEntries entries={all.filter((item) => item.planId === entry.id)}
            disabled={pending} toggle={toggle} onOpen={openEntry} onComplete={setTodoDone} />}
          {entry.kind === 'plan' && <div className="chat-defaults-actions" aria-label="Plan session">
            {entry.sessionId && <>
              {linkedSession?.title && <span className="settings-label">{linkedSession.title}</span>}
              <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void action(() => openSession(entry.sessionId!))}>Open linked session</button>
              <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void action(async () => {
                await linkProjectPlanSession(folder, entry, '')
                await refresh()
              })}>Unlink session</button>
            </>}
            {project.canPin && currentId && entry.sessionId !== currentId && <button type="button" className="btn btn-xs" disabled={pending}
              onClick={() => void action(async () => { await linkProjectPlanSession(folder, entry, currentId); await refresh() })}>
              Link current session
            </button>}
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => {
              const canResume = linkedSession && !linkedSession.archivedAt && !linkedSession.folderGone && !linkedSession.worktree?.removed
              run(entry, canResume ? 'linked' : 'new', { intent: 'improve' })
            }}>Improve plan</button>
          </div>}
          <div className="chat-defaults-actions">
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => setDraft(entry)}>Edit entry</button>
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => setConfirm(entry.id)}>Delete entry</button>
            {project.canPin && currentId && entry.kind !== 'todo' && <button type="button" className="btn btn-xs" disabled={pending}
              onClick={() => void action(async () => { await setProjectEntryPin(folder, entry.id, currentId, !pinned); await refresh() })}>
              {pinned ? 'Unpin from session' : 'Pin to session'}
            </button>}
            {entry.kind !== 'note' && <>
              {canQueue && <button type="button" className="btn btn-xs" disabled={pending} onClick={() => run(entry, 'current')}>Send to current session</button>}
              <button type="button" className="btn btn-xs" disabled={pending} onClick={() => prepareRun(entry, 'new')}>Run in new session</button>
              {project.git && <button type="button" className="btn btn-xs" disabled={pending} onClick={() => prepareRun(entry, 'worktree')}>Run in worktree</button>}
            </>}
          </div>
          {confirm === entry.id && <div className="chat-defaults-actions">
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => void action(async () => {
              await deleteProjectEntry(folder, entry); setSelected(''); setConfirm(''); await refresh()
            })}>Confirm deletion</button>
            <button type="button" className="btn btn-xs" disabled={pending} onClick={() => setConfirm('')}>Cancel</button>
          </div>}
        </article>}
      </div>
      {planRun && <ProjectPlanRunDialog title={planRun.entry.title} target={planRun.target} pending={pending} error={error}
        onClose={() => { setError(''); setPlanRun(undefined) }}
        onStart={(tokenBudget) => run(planRun.entry, planRun.target, { tokenBudget })} />}
    </>}
  </div>
}

function ProjectPlanRunDialog({ title, target, pending, error, onClose, onStart }: {
  title: string; target: NewPlanTarget; pending: boolean; error: string
  onClose: () => void; onStart: (tokenBudget: number | undefined) => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [goal, setGoal] = useState(false)
  const [budget, setBudget] = useState(loadDefaultGoalBudget)
  const tokens = parseGoalBudget(budget)
  const valid = !goal || tokens !== undefined
  const heading = target === 'worktree' ? 'Run plan in worktree' : 'Run plan in new session'
  useEffect(() => { dialog.current?.showModal() }, [])

  return createPortal(<dialog ref={dialog} className="fork-dialog project-plan-run" aria-label={heading}
    onCancel={(event) => { event.preventDefault(); if (!pending) onClose() }}>
    <form onSubmit={(event) => {
      event.preventDefault()
      if (!pending && valid) onStart(goal ? tokens : undefined)
    }}>
      <h3>{heading}</h3>
      <p>{title}</p>
      <label className="settings-check"><input type="checkbox" checked={goal} disabled={pending}
        onChange={(event) => setGoal(event.target.checked)} /> Run as goal</label>
      {goal && <fieldset disabled={pending}><BudgetField budget={budget} onChange={setBudget} /></fieldset>}
      {!valid && <p role="alert">Enter a whole number of tokens or leave the budget blank.</p>}
      {error && <p role="alert">{error}</p>}
      <div className="fork-dialog-actions">
        <button type="button" className="btn btn-ghost" disabled={pending} onClick={onClose}>Cancel</button>
        <button type="submit" className="btn btn-primary" disabled={pending || !valid}>{pending ? 'Starting…' : 'Start session'}</button>
      </div>
    </form>
  </dialog>, document.body)
}

function EntryLinks({ draft, entries, disabled, onChange }: {
  draft: ProjectEntry; entries: ProjectEntry[]; disabled: boolean; onChange: (entry: ProjectEntry) => void
}) {
  const plans = entries.filter((item) => item.kind === 'plan')
  const prerequisites = draft.kind === 'todo' && draft.planId
    ? entries.filter((item) => item.kind === 'todo' && item.id !== draft.id && item.planId === draft.planId)
    : []
  return <>
    <label>Plan<select className="field" disabled={disabled} value={draft.planId ?? ''}
      onChange={(event) => onChange({ ...draft, planId: event.target.value, dependsOn: [] })}>
      <option value="">No plan</option>
      {plans.map((plan) => <option key={plan.id} value={plan.id}>{plan.title}</option>)}
    </select></label>
    {prerequisites.length > 0 && <fieldset className="knowledge-prerequisites" disabled={disabled}>
      <legend>Prerequisites</legend>
      {prerequisites.map((item) => <label key={item.id}>
        <input type="checkbox" aria-label={`Depends on ${item.title}`} checked={draft.dependsOn?.includes(item.id) ?? false}
          onChange={(event) => {
            const previous = draft.dependsOn ?? []
            onChange({ ...draft, dependsOn: event.target.checked ? [...previous, item.id] : previous.filter((id) => id !== item.id) })
          }} />
        {item.title}
      </label>)}
    </fieldset>}
  </>
}

function TodoCheckbox({ entry, done, disabled, onChange }: {
  entry: ProjectEntry; done: boolean; disabled: boolean; onChange: (entry: ProjectEntry, done: boolean) => void
}) {
  return <input type="checkbox" aria-label={`Complete ${entry.title}`} disabled={disabled}
    checked={done} onChange={(event) => onChange(entry, event.target.checked)} />
}

function PlanEntries({ entries, disabled, toggle, onOpen, onComplete }: {
  entries: ProjectEntry[]; disabled: boolean; toggle?: { id: string; done: boolean };
  onOpen: (entry: ProjectEntry) => void; onComplete: (entry: ProjectEntry, done: boolean) => void
}) {
  const todos = entries.filter((item) => item.kind === 'todo')
  const notes = entries.filter((item) => item.kind === 'note')
  return <>
    {todos.length > 0 && <>
      <h4>Todos</h4>
      <ul className="knowledge-list" aria-label="Todos in this plan">{todos.map((todo) => <li key={todo.id}>
        <TodoCheckbox entry={todo} done={toggle?.id === todo.id ? toggle.done : todo.done} disabled={disabled} onChange={onComplete} />
        <button type="button" className="btn btn-ghost" disabled={disabled} onClick={() => onOpen(todo)}>{todo.title}</button>
        {todo.blocked && <small className="settings-label">Blocked</small>}
      </li>)}</ul>
    </>}
    {notes.length > 0 && <>
      <h4>Notes</h4>
      <ul className="knowledge-list" aria-label="Notes in this plan">{notes.map((note) => <li key={note.id}>
        <button type="button" className="btn btn-ghost" disabled={disabled} onClick={() => onOpen(note)}>{note.title}</button>
      </li>)}</ul>
    </>}
  </>
}

function PlanProgress({ body }: { body: string }) {
  let inSteps = false
  let fence = ''
  let total = 0
  let done = 0
  for (const line of body.split(/\r?\n/)) {
    const marker = line.match(/^\s*(`{3,}|~{3,})/)?.[1]
    if (marker) {
      if (!fence) fence = marker
      else if (marker[0] === fence[0] && marker.length >= fence.length) fence = ''
      continue
    }
    if (fence) continue
    if (/^#{1,2}\s+/.test(line)) {
      inSteps = /^##\s+Steps\s*$/i.test(line)
      continue
    }
    const item = inSteps && line.match(/^\s*[-*+]\s+\[([ xX])\](?:\s|$)/)
    if (item) {
      total++
      if (item[1].toLowerCase() === 'x') done++
    }
  }
  return total > 0 ? <p className="settings-label">{done} of {total} steps complete</p> : null
}
