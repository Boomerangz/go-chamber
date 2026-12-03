import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import {
  changeGitBoardLabels, changeGitBoardPeople, gitBoardLabels, gitBoardPeople, type GitBoardItem, type GitBoardLabel,
  type GitBoardPeopleRole, type GitBoardSelectionChange, type GitBoardSelectionResult, type HostedRepository,
} from '../../lib/api'
import { describeError } from '../../stores/notices'

interface RepositoryProps { cwd: string; repo: HostedRepository }
interface EditorProps extends RepositoryProps {
  item: GitBoardItem
  editable: boolean
  refreshing: boolean
  itemUpdated: (item: GitBoardItem) => void
}
interface SelectionOption extends GitBoardLabel { caption?: string }
type LoadChoices = (signal: AbortSignal) => Promise<SelectionOption[]>

export function GitBoardLabelFilter({ cwd, repo, labels, change }: RepositoryProps & {
  labels: string[]; change: (selected: string[]) => void
}) {
  const [open, setOpen] = useState(false)
  const close = () => setOpen(false)
  const loadChoices = useCallback((signal: AbortSignal) => gitBoardLabels(cwd, repo, signal), [cwd, repo])
  return <>
    <button type="button" className="btn btn-xs" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(!open)}>
      Filter labels{labels.length ? ` (${labels.length})` : ''}
    </button>
    {open && <SelectionPicker title="Filter labels" searchLabel="Search labels" loadChoices={loadChoices} checked={labels} known={labels} close={close} filter
      choose={(name, selected) => change(selected ? [...labels, name].sort() : labels.filter((label) => label !== name))}
      disabled={(label) => !labels.includes(label.name) && (labels.length >= 100 || (repo.host === 'gitlab.com' && label.name.includes(',')))}>
      {labels.length > 0 && <button type="button" className="btn btn-ghost btn-xs" onClick={() => change([])}>Clear labels</button>}
      <button type="button" className="btn btn-xs" onClick={close}>Done</button>
    </SelectionPicker>}
  </>
}

export function GitBoardLabelEditor({ cwd, repo, item, editable, refreshing, itemUpdated }: EditorProps) {
  const loadChoices = useCallback((signal: AbortSignal) => gitBoardLabels(cwd, repo, signal), [cwd, repo])
  const labels = item.labels ?? []
  return <SelectionEditor title="Edit labels" searchLabel="Search labels" emptyText="No matching labels." editable={editable} refreshing={refreshing}
    itemUpdated={itemUpdated} selected={(current) => current.labels ?? []} item={item} loadChoices={loadChoices}
    saveSelection={(change) => changeGitBoardLabels(cwd, repo, item, change)}>
    {labels.length > 0 && <div className="git-board-labels" aria-label="Labels">{labels.map((name) => <span key={name}>{name}</span>)}</div>}
  </SelectionEditor>
}

export function GitBoardPeopleEditor({ cwd, repo, item, role, editable, refreshing, itemUpdated }: EditorProps & { role: GitBoardPeopleRole }) {
  const { kind, number } = item
  const loadChoices = useCallback(async (signal: AbortSignal) => {
    const people = await gitBoardPeople(cwd, repo, { kind, number }, role, signal)
    return people.map((person) => ({ name: person.username, caption: person.name === person.username ? undefined : person.name }))
  }, [cwd, repo, kind, number, role])
  const people = item[role] ?? []
  return <SelectionEditor title={role === 'assignees' ? 'Edit assignees' : 'Edit reviewers'} searchLabel="Search people" emptyText="No matching people."
    editable={editable} refreshing={refreshing} itemUpdated={itemUpdated} selected={(current) => current[role] ?? []} item={item} loadChoices={loadChoices}
    saveSelection={(change) => changeGitBoardPeople(cwd, repo, item, role, change)}>
    {people.length > 0 && <p>{role === 'assignees' ? 'Assigned to' : 'Reviewers'} {people.join(', ')}</p>}
  </SelectionEditor>
}

function SelectionEditor({ title, searchLabel, emptyText, item, selected, loadChoices, saveSelection, editable, refreshing, itemUpdated, children }: {
  title: string; searchLabel: string; emptyText: string; item: GitBoardItem; selected: (item: GitBoardItem) => string[]
  loadChoices: LoadChoices; saveSelection: (change: GitBoardSelectionChange) => Promise<GitBoardSelectionResult>
  editable: boolean; refreshing: boolean; itemUpdated: (item: GitBoardItem) => void; children: ReactNode
}) {
  const [draft, setDraft] = useState<{ base: string[]; checked: string[] }>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const values = selected(item)
  const close = () => { setDraft(undefined); setError('') }

  const save = async () => {
    if (!draft || busy || refreshing || !editable) return
    const add = draft.checked.filter((name) => !draft.base.includes(name))
    const remove = draft.base.filter((name) => !draft.checked.includes(name))
    if (!add.length && !remove.length) { close(); return }
    setBusy(true)
    setError('')
    try {
      const result = await saveSelection({ add, remove })
      itemUpdated(result.item)
      if (result.warning) {
        const base = selected(result.item)
        const remainingRemove = result.remaining.remove ?? []
        setDraft({ base, checked: [...base.filter((name) => !remainingRemove.includes(name)), ...(result.remaining.add ?? [])] })
        setError(result.warning)
      } else close()
    } catch (err) {
      setError(describeError(err))
    } finally { setBusy(false) }
  }

  if (!values.length && !editable && !draft) return null
  return <div className="git-board-label-row">
    {children}
    {editable && <button type="button" className="btn btn-xs" disabled={refreshing} aria-haspopup="dialog" onClick={() => {
      setDraft({ base: values, checked: values }); setError('')
    }}>{title}</button>}
    {draft && <SelectionPicker title={title} searchLabel={searchLabel} emptyText={emptyText} loadChoices={loadChoices} known={[...draft.base, ...draft.checked]} checked={draft.checked} busy={busy} error={error} close={close}
      choose={(name, selected) => setDraft({ ...draft, checked: selected ? [...draft.checked, name] : draft.checked.filter((label) => label !== name) })}
      disabled={(label) => label.archived === true && !draft.base.includes(label.name)}>
      <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={close}>Cancel</button>
      <button type="button" className="btn btn-primary btn-xs" disabled={busy || refreshing || !editable} onClick={() => void save()}>
        {busy ? 'Saving…' : 'Done'}
      </button>
    </SelectionPicker>}
  </div>
}

function SelectionPicker({ title, searchLabel, emptyText = 'No matching labels.', loadChoices, known, checked, choose, disabled, close, children, filter, busy, error }: {
  title: string; searchLabel: string; emptyText?: string; loadChoices: LoadChoices
  known: string[]; checked: string[]; choose: (name: string, selected: boolean) => void
  disabled: (option: SelectionOption) => boolean; close: () => void; children: ReactNode; filter?: boolean; busy?: boolean; error?: string
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [search, setSearch] = useState('')
  const [catalog, setCatalog] = useState<SelectionOption[]>()
  const [loadError, setLoadError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const element = dialog.current
    if (filter) element?.show()
    else element?.showModal()
    return () => element?.close()
  }, [filter])

  useEffect(() => {
    const controller = new AbortController()
    void loadChoices(controller.signal).then((result) => {
      if (!controller.signal.aborted) setCatalog(result)
    }).catch((err: unknown) => {
      if (!controller.signal.aborted) setLoadError(describeError(err))
    })
    return () => controller.abort()
  }, [loadChoices, attempt])

  const options = new Map<string, SelectionOption>(known.map((name) => [name, { name }]))
  for (const label of catalog ?? []) options.set(label.name, label)
  const term = search.trim().toLowerCase()
  const matches = [...options.values()].filter((option) => [option.name, option.description, option.caption].some((value) => value?.toLowerCase().includes(term)))
    .sort((a, b) => a.name.localeCompare(b.name))

  return createPortal(<dialog ref={dialog} className={`fork-dialog git-board-label-picker${filter ? ' git-board-label-filter' : ''}`} aria-label={title}
    onCancel={(event) => { event.preventDefault(); if (!busy) close() }}
    onKeyDown={(event) => {
      if (event.key === 'Escape' && filter) { event.stopPropagation(); close() }
      if (event.key === 'Enter' && event.target instanceof HTMLInputElement && event.target.type === 'search') event.preventDefault()
    }}>
    <h3>{title}</h3>
    <input type="search" autoFocus className="field" aria-label={searchLabel} placeholder={searchLabel} value={search}
      onChange={(event) => setSearch(event.target.value)} />
    {!catalog && !loadError && <p role="status">Loading choices…</p>}
    {loadError && <div className="git-board-actions"><p role="alert">{loadError}</p>
      <button type="button" className="btn btn-xs" onClick={() => { setLoadError(''); setAttempt(attempt + 1) }}>Retry catalog</button>
    </div>}
    {!!catalog && !matches.length && <p>{emptyText}</p>}
    {!!matches.length && <div className="git-board-label-options">
      {matches.map((label) => <label key={label.name} title={label.description}>
        <input type="checkbox" aria-label={label.name} checked={checked.includes(label.name)} disabled={busy || disabled(label)}
          onChange={(event) => choose(label.name, event.target.checked)} />
        {label.color && <span aria-hidden="true" className="git-board-label-color" style={{ backgroundColor: label.color }} />}
        <span>{label.name}</span>{label.caption && <small>{label.caption}</small>}{label.archived && <small>Archived</small>}
      </label>)}
    </div>}
    {error && <p role="alert">{error}</p>}
    <footer className="fork-dialog-actions">{children}</footer>
  </dialog>, document.body)
}
