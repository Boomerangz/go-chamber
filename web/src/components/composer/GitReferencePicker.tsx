import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import {
  gitBoardItems, gitBoardRepositories, type GitBoardItem, type GitBoardKind, type GitBoardPage, type GitBoardRepositories, type GitBoardState,
} from '../../lib/api'
import { ALL_REPOSITORIES, offersAllRepositories, repositoryKey, repositoryLabel } from '../../lib/git-board'
import { gitReferenceLabel } from '../../lib/git-references'
import { describeError } from '../../stores/notices'
import './GitReferencePicker.css'

interface Props {
  cwd: string
  alreadyLinked: string[]
  limit: number
  onAttach: (urls: string[]) => void
  onClose: () => void
}

const firstPage = { search: '', page: 1, revision: 0 }

export default function GitReferencePicker({ cwd, alreadyLinked, limit, onAttach, onClose }: Props) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [discovery, setDiscovery] = useState<{ catalog?: GitBoardRepositories; error?: string }>()
  const [scope, setScope] = useState('')
  const [kind, setKind] = useState<GitBoardKind>('issue')
  const [state, setState] = useState<GitBoardState>('open')
  const [input, setInput] = useState('')
  const [query, setQuery] = useState(firstPage)
  const [result, setResult] = useState<{ key: string; page: number; revision: number; value?: GitBoardPage; error?: string }>()
  const [selected, setSelected] = useState<GitBoardItem[]>([])
  const catalog = discovery?.catalog
  const repos = catalog?.repositories
  const offerAll = offersAllRepositories(catalog)
  const all = offerAll && (!scope || scope === ALL_REPOSITORIES)
  const repo = all ? undefined : repos?.find((remote) => repositoryKey(remote) === scope) ?? repos?.[0]
  const repoKey = all ? ALL_REPOSITORIES : repositoryKey(repo)
  const queryKey = JSON.stringify([repoKey, kind, state, query.search])
  const list = result?.key === queryKey ? result : undefined
  const searching = !!repoKey && (list?.page !== query.page || list.revision !== query.revision)

  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    void gitBoardRepositories(cwd, signal).then((catalog) => {
      if (!signal.aborted) setDiscovery({ catalog })
    }, (error: unknown) => {
      if (!signal.aborted) setDiscovery({ error: describeError(error) })
    })
    return () => controller.abort()
  }, [cwd])

  useEffect(() => {
    if (!repo && !all) return
    const controller = new AbortController()
    const { signal } = controller
    const { page, revision, search } = query
    void gitBoardItems(cwd, repo, kind, { state, page, search, people: '', labels: [] }, signal).then((value) => {
      if (signal.aborted) return
      setResult((previous) => {
        const earlier = page > 1 && previous?.key === queryKey ? previous.value?.items ?? [] : []
        const items = new Map([...earlier, ...value.items].map((item) => [item.url, item]))
        return { key: queryKey, page, revision, value: { ...value, items: [...items.values()] } }
      })
    }, (error: unknown) => {
      if (!signal.aborted) setResult((previous) => ({
        key: queryKey, page, revision, error: describeError(error), value: previous?.key === queryKey ? previous.value : undefined,
      }))
    })
    return () => controller.abort()
  }, [cwd, repo, all, kind, state, query, queryKey])

  const changeContext = () => {
    setInput('')
    setQuery(firstPage)
  }
  const chooseKind = (next: GitBoardKind) => {
    if (next === kind) return
    setKind(next)
    if (next === 'issue' && state === 'merged') setState('open')
    changeContext()
  }
  const toggle = (item: GitBoardItem) => setSelected((items) => items.some((entry) => entry.url === item.url)
    ? items.filter((entry) => entry.url !== item.url)
    : items.length < limit ? [...items, item] : items)

  return createPortal(<dialog ref={dialog} className="fork-dialog git-reference-picker" aria-label="Link issue or pull request"
    onCancel={(event) => { event.preventDefault(); onClose() }}>
    <h3>Link issue or pull request</h3>
    <form className="git-reference-search" onSubmit={(event) => {
      event.preventDefault()
      setQuery(({ revision }) => ({ search: input.trim(), page: 1, revision: revision + 1 }))
    }}>
      {repos && (repos.length > 1 || offerAll) && <label>Repository<select className="field" value={repoKey} onChange={(event) => {
        setScope(event.target.value)
        changeContext()
      }}>
        {offerAll && <option value={ALL_REPOSITORIES}>All repositories</option>}
        {repos.map((remote) => <option key={repositoryKey(remote)} value={repositoryKey(remote)}>{repositoryLabel(remote)}</option>)}
      </select></label>}
      {repo && repos?.length === 1 && !offerAll && <p>{repositoryLabel(repo)}</p>}
      <div className="git-reference-picker-filters">
        <div className="segmented" role="group" aria-label="Item type">
          <button type="button" aria-pressed={kind === 'issue'} onClick={() => chooseKind('issue')}>Issues</button>
          <button type="button" aria-pressed={kind === 'pull-request'} onClick={() => chooseKind('pull-request')}>Pull requests</button>
        </div>
        <label>Status<select className="field" value={state} onChange={(event) => {
          setState(event.target.value as GitBoardState)
          setQuery((previous) => ({ ...previous, page: 1 }))
        }}>
          <option value="open">Open</option><option value="closed">Closed</option><option value="all">All</option>
          {kind === 'pull-request' && <option value="merged">Merged</option>}
        </select></label>
      </div>
      <div className="git-reference-picker-filters">
        <label>Search items<input type="search" className="field" maxLength={512} placeholder="Title, number or link" autoFocus
          value={input} onChange={(event) => setInput(event.target.value)} /></label>
        <button type="submit" className="btn btn-xs" disabled={!repoKey}>Search</button>
      </div>
    </form>
    {!discovery && <p role="status">Loading repositories…</p>}
    {discovery?.error && <p role="alert">{discovery.error}</p>}
    {repos?.length === 0 && <p>This project has no GitHub.com or GitLab.com repository.</p>}
    {searching && <p role="status">Loading items…</p>}
    {list?.error && <div><p role="alert">{list.error}</p>
      <button type="button" className="btn btn-xs" onClick={() => setQuery((previous) => ({ ...previous, revision: previous.revision + 1 }))}>Retry</button>
    </div>}
    {list?.value?.incomplete && <p role="status">The Git host returned a limited result set.</p>}
    {!list?.error && list?.value?.items.length === 0 && <p>No matching items.</p>}
    <ul className="git-reference-picker-results">
      {list?.value?.items.map((item) => {
        const linked = alreadyLinked.includes(item.url)
        const checked = selected.some((entry) => entry.url === item.url)
        return <li key={item.url}><label>
          <input type="checkbox" checked={linked || checked} disabled={linked || (!checked && selected.length >= limit)}
            onChange={() => toggle(item)} />
          <span>{gitReferenceLabel(item)}
            <small>{item.repository && `${item.repository.repository} · `}{item.state}{linked && ' · Already attached'}</small>
          </span>
        </label></li>
      })}
    </ul>
    {!list?.error && list?.value?.more && <button type="button" className="btn btn-xs" disabled={searching}
      onClick={() => setQuery((previous) => ({ ...previous, page: previous.page + 1 }))}>Load more</button>}
    {limit === 0 && <p>The draft already contains five Git references.</p>}
    {selected.length > 0 && <ul className="git-reference-selection" aria-label="Selected items">
      {selected.map((item) => <li key={item.url}>
        <button type="button" className="btn btn-xs" aria-label={`Remove ${gitReferenceLabel(item)} from selection`}
          onClick={() => toggle(item)}>{gitReferenceLabel(item)} ×</button>
      </li>)}
    </ul>}
    <div className="fork-dialog-actions">
      <button type="button" className="btn btn-ghost" onClick={onClose}>Cancel</button>
      <button type="button" className="btn btn-primary" disabled={!selected.length} onClick={() => onAttach(selected.map((item) => item.url))}>
        {selected.length ? `Attach ${selected.length} ${selected.length === 1 ? 'item' : 'items'}` : 'Attach selected'}
      </button>
    </div>
  </dialog>, document.body)
}
