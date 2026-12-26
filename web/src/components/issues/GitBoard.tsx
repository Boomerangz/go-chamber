import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import {
  gitBoardDetail, gitBoardItems, gitBoardRepositories, previewPullRequest,
  type GitBoardDetail, type GitBoardExclusion, type GitBoardItem, type GitBoardKind, type GitBoardPage,
  type GitBoardPeople, type GitBoardReference, type GitBoardState, type HostedRepository, type Session,
} from '../../lib/api'
import { basename } from '../../lib/format'
import { ALL_REPOSITORIES, offersAllRepositories, repositoryKey, repositoryLabel } from '../../lib/git-board'
import { recentProjects, startFolder } from '../../lib/sessions'
import { useSessionStore } from '../../stores/session'
import { useLayoutStore } from '../../stores/layout'
import { keepPullRequestView } from '../../stores/changesView'
import { appendDraft } from '../../stores/drafts'
import { describeError } from '../../stores/notices'
import FolderPicker from '../folders/FolderPicker'
import GitBoardMetadata from './GitBoardMetadata'
import GitBoardActivity from './GitBoardActivity'
import GitBoardChecks from './GitBoardChecks'
import GitBoardMerge from './GitBoardMerge'
import GitBoardBaseBranch from './GitBoardBaseBranch'
import GitBoardBranchUpdate from './GitBoardBranchUpdate'
import { GitBoardLabelEditor, GitBoardLabelFilter, GitBoardPeopleEditor } from './GitBoardSelections'
import './GitBoard.css'

interface Filters { state: GitBoardState; people: GitBoardPeople; labels?: string[]; label?: string }
interface Preferences { project?: string; kind: GitBoardKind; remotes: Record<string, string>; filters: Record<string, Filters> }
const PREFS = 'gc.gitBoard'
const defaults: Filters = { state: 'open', people: '' }

function preferences(): Preferences {
  try {
    const saved = JSON.parse(localStorage.getItem(PREFS) ?? 'null') as Partial<Preferences> | null
    return { project: saved?.project, kind: saved?.kind === 'pull-request' ? 'pull-request' : 'issue', remotes: saved?.remotes ?? {}, filters: saved?.filters ?? {} }
  } catch {
    return { kind: 'issue', remotes: {}, filters: {} }
  }
}

type ItemSelection = Pick<GitBoardItem, 'kind' | 'number' | 'repository'>

function itemKey(item?: ItemSelection): string { return item ? `${repositoryKey(item.repository)}:${item.kind}/${item.number}` : '' }
function matchesReference(repo: HostedRepository, reference: GitBoardReference): boolean {
  return repo.host === reference.host && repo.repository.toLowerCase() === reference.repository.toLowerCase()
}

function boardReference(value: string, repositories: HostedRepository[]): GitBoardReference | undefined {
  let url: URL
  try { url = new URL(value) } catch { return }
  if (url.protocol !== 'https:' || url.username || url.password || url.port || url.pathname.includes('%')) return
  const repo = repositories.find((remote) => url.href.toLowerCase().startsWith(`${remote.url.toLowerCase()}/`))
  if (!repo) return
  const path = url.href.slice(repo.url.length).split(/[?#]/, 1)[0] ?? ''
  const match = repo.host === 'github.com'
    ? /^\/(issues|pull)\/([1-9][0-9]*)(?:\/(?:files|diffs|commits|checks))?\/?$/.exec(path)
    : /^\/-\/(issues|merge_requests)\/([1-9][0-9]*)(?:\/(?:files|diffs|commits|checks))?\/?$/.exec(path)
  const number = Number(match?.[2])
  if (!match || !Number.isSafeInteger(number)) return
  return { host: repo.host, repository: repo.repository, kind: match[1] === 'issues' ? 'issue' : 'pull-request', number, url: url.href }
}
function itemNumber(item: GitBoardItem, repo: HostedRepository): string {
  return `${item.kind === 'pull-request' && repo.host === 'gitlab.com' ? '!' : '#'}${item.number}`
}

function leaveBoard() {
  const state = useSessionStore.getState()
  state.setPane(state.activeId ? 'chat' : 'sessions')
}

const boardMarkdown = {
  img: ({ alt }: { alt?: string }) => <>{alt}</>,
  a: ({ href, children }: { href?: string; children?: React.ReactNode }) => <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>,
}

export default function GitBoard() {
  const sessions = useSessionStore((s) => s.sessions)
  const activeId = useSessionStore((s) => s.activeId)
  const [prefs, setPrefs] = useState(preferences)
  const [browse, setBrowse] = useState(false)
  const [queryText, setQueryText] = useState('')
  const [search, setSearch] = useState('')
  const [selected, setSelected] = useState<ItemSelection>()
  const [linkedTrail, setLinkedTrail] = useState<GitBoardReference[]>([])
  const previewElement = useRef<HTMLElement>(null)
  const [repoResult, setRepoResult] = useState<{
    cwd: string; root?: string; gitRoot?: boolean; repositories?: HostedRepository[]; excluded?: GitBoardExclusion[]; error?: string
  }>()
  const [listing, setListing] = useState<{
    key: string; request: number; items: GitBoardItem[]; more: boolean; page: number; incomplete?: boolean; exact?: boolean; excluded?: GitBoardExclusion[]; error?: string
  }>()
  const [detailResult, setDetailResult] = useState<{ key: string; revision: number; detail?: GitBoardDetail; error?: string }>()
  const [detailRevision, setDetailRevision] = useState(0)
  const [pageRequest, setPageRequest] = useState<{ key: string; page: number; number: number }>()
  const projects = recentProjects(sessions, 100)
  const active = sessions.find((s) => s.id === activeId)
  const cwd = prefs.project || (active && startFolder(sessions)(active)) || projects[0]?.cwd || ''
  const repositories = repoResult?.cwd === cwd ? repoResult.repositories : undefined
  const chosenRepo = repositories?.find((item) => repositoryKey(item) === prefs.remotes[cwd])
  const offerAll = !!repositories && offersAllRepositories({
    gitRoot: repoResult?.gitRoot ?? true, repositories, excluded: repoResult?.excluded,
  })
  const all = offerAll && !chosenRepo
  const repo = chosenRepo ?? (all ? undefined : repositories?.[0])
  const repoKey = all ? ALL_REPOSITORIES : repositoryKey(repo)
  const kind = prefs.kind
  const filterKey = `${cwd}:${repoKey}:${prefs.kind}`
  const filters = prefs.filters[filterKey] ?? defaults
  const { state, people } = filters
  const labelFilter = useMemo(() => filters.labels ?? (filters.label ? [filters.label] : []), [filters.labels, filters.label])
  const queryKey = `${filterKey}:${state}:${people}:${JSON.stringify([labelFilter, search])}`
  const requested = pageRequest?.key === queryKey ? pageRequest : undefined
  const requestedPage = requested?.page ?? 1
  const requestNumber = requested?.number ?? 0
  const currentList = listing?.key === queryKey ? listing : undefined
  const listBusy = currentList?.request !== requestNumber
  const linked = linkedTrail.at(-1)
  const selectedRepo = selected?.repository ?? repo
  const linkedRepo = (reference: GitBoardReference) => selectedRepo && matchesReference(selectedRepo, reference)
    ? selectedRepo : repositories?.find((remote) => matchesReference(remote, reference))
  const detailRepo = linked ? linkedRepo(linked) : selectedRepo
  const detailKind = (linked ?? selected)?.kind
  const detailNumber = (linked ?? selected)?.number
  const detailKey = `${filterKey}:${repositoryKey(detailRepo)}:${detailKind}/${detailNumber}`
  const currentDetail = detailResult?.key === detailKey ? detailResult : undefined

  useEffect(() => {
    try { localStorage.setItem(PREFS, JSON.stringify(prefs)) } catch { /* Storage is optional. */ }
  }, [prefs])

  useEffect(() => {
    if (!cwd) return
    const controller = new AbortController()
    void gitBoardRepositories(cwd, controller.signal).then((result) => {
      if (!controller.signal.aborted) setRepoResult({ cwd, ...result })
    }).catch((err: unknown) => {
      if (!controller.signal.aborted) setRepoResult({ cwd, error: describeError(err) })
    })
    return () => controller.abort()
  }, [cwd])

  useEffect(() => {
    if (!repo && !all) return
    const controller = new AbortController()
    const { signal } = controller
    void gitBoardItems(cwd, repo, kind,
      { state, people, labels: labelFilter, search, page: requestedPage }, signal).then((result: GitBoardPage) => {
      if (signal.aborted) return
      setListing((previous) => {
        const merged = new Map((requestedPage > 1 && previous?.key === queryKey ? previous.items : []).map((entry) => [itemKey(entry), entry]))
        for (const entry of result.items) merged.set(itemKey(entry), entry)
        return { key: queryKey, request: requestNumber, items: [...merged.values()], more: result.more, page: requestedPage,
          incomplete: result.incomplete, exact: result.exact, excluded: result.excluded }
      })
      if (result.exact && result.items.length === 1 && result.items[0]) {
        const { kind, number, repository } = result.items[0]
        setSelected({ kind, number, repository })
      }
    }).catch((err: unknown) => {
      if (signal.aborted) return
      setListing((previous) => ({ ...(previous?.key === queryKey ? previous : { key: queryKey, items: [], more: false, page: 0 }),
        request: requestNumber, error: describeError(err) }))
    })
    return () => controller.abort()
  }, [repo, all, cwd, kind, state, people, labelFilter, search, queryKey, requestedPage, requestNumber])

  useEffect(() => {
    if (!detailRepo || !detailKind || !detailNumber) return
    const controller = new AbortController()
    void gitBoardDetail(cwd, detailRepo, detailKind, detailNumber, controller.signal).then((detail) => {
      if (!controller.signal.aborted) setDetailResult({ key: detailKey, revision: detailRevision, detail })
    }).catch((err: unknown) => {
      if (!controller.signal.aborted) setDetailResult((previous) => ({ key: detailKey, revision: detailRevision,
        detail: previous?.key === detailKey ? previous.detail : undefined, error: describeError(err) }))
    })
    return () => controller.abort()
  }, [cwd, detailRepo, detailKind, detailNumber, detailKey, detailRevision])

  useEffect(() => {
    if (linkedTrail.length) {
      previewElement.current?.scrollTo(0, 0)
      previewElement.current?.focus({ preventScroll: true })
      previewElement.current?.scrollIntoView({ block: 'nearest' })
    }
  }, [linkedTrail])

  const select = (selection?: ItemSelection) => {
    setSelected(selection)
    setLinkedTrail([])
  }

  const openReference = (reference: GitBoardReference) => {
    if (!linkedRepo(reference)) return false
    if (currentDetail?.detail?.item.url !== reference.url) setLinkedTrail((current) => [...current, reference])
    return true
  }

  const changeContext = (change: (previous: Preferences) => Preferences) => {
    setPrefs(change)
    select()
    setQueryText('')
    setSearch('')
    setPageRequest(undefined)
  }

  const changeFilters = (patch: Partial<Filters>) => {
    select()
    setPageRequest(undefined)
    setPrefs((previous) => ({ ...previous, filters: { ...previous.filters, [filterKey]: { ...filters, ...patch } } }))
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const reference = boardReference(queryText.trim(), repositories ?? [])
    if (reference && (repo ? !matchesReference(repo, reference) : reference.host !== 'github.com') && openReference(reference)) {
      setQueryText(search)
      return
    }
    select()
    if (queryText.trim() === search) reload(1)
    else {
      setSearch(queryText.trim())
      setPageRequest(undefined)
    }
  }

  const reload = (page: number) => {
    setPageRequest((previous) => ({ key: queryKey, page, number: (previous?.number ?? 0) + 1 }))
  }

  const refreshPreview = () => setDetailRevision((current) => current + 1)
  const itemUpdated = (updated: GitBoardItem, peopleChanged = false) => {
    const ownList = all ? detailRepo?.host === 'github.com' : repositoryKey(detailRepo) === repoKey && (!linked || detailKind === kind)
    const refreshSearch = ownList && search !== '' && detailRepo?.host === 'github.com'
    const row = all ? { ...updated, repository: detailRepo } : updated
    setListing((previous) => {
      if (!ownList || previous?.key !== queryKey) return previous
      const matchesLabels = labelFilter.every((name) => updated.labels?.includes(name))
      const matches = refreshSearch || previous.exact || (matchesLabels && (state === 'all' || updated.state === state))
      const items = [...previous.items]
      const at = items.findIndex((entry) => itemKey(entry) === itemKey(row))
      if (at >= 0) items.splice(at, 1, ...(matches ? [row] : []))
      else if (matches && !linked && !refreshSearch) items.unshift(row)
      return { ...previous, items }
    })
    setDetailResult((previous) => previous?.key === detailKey && previous.detail ? {
      ...previous, detail: { ...previous.detail, item: updated },
    } : previous)
    refreshPreview()
    if (refreshSearch || (ownList && peopleChanged && (people === 'assigned' || people === 'review'))) reload(1)
  }

  return <main className="git-board" aria-label="Issues & PRs">
    <header className="git-board-header"><h2>Issues &amp; PRs</h2><button type="button" className="btn btn-xs" onClick={leaveBoard}>Back to workspace</button></header>
    <form className="git-board-toolbar" onSubmit={submit}>
      <label>Project<select className="field" value={cwd} onChange={(event) => {
        const value = event.target.value
        if (value === 'browse') setBrowse(true)
        else changeContext((old) => ({ ...old, project: value }))
      }}>
        {!cwd && <option value="">Select a project</option>}
        {cwd && !projects.some((project) => project.cwd === cwd) && <option value={cwd}>{basename(cwd)}</option>}
        {projects.map((project) => <option value={project.cwd} key={project.cwd}>{project.name}</option>)}
        <option value="browse">Browse folders…</option>
      </select></label>
      {repositories && (offerAll || repositories.length > 1) && <label>Repository<select className="field" value={repoKey} onChange={(event) => {
        const url = event.target.value
        changeContext((old) => ({ ...old, remotes: { ...old.remotes, [cwd]: url } }))
      }}>
        {offerAll && <option value={ALL_REPOSITORIES}>All repositories</option>}
        {repositories.map((remote) => <option key={repositoryKey(remote)} value={repositoryKey(remote)}>
          {repositoryLabel(remote)}
        </option>)}
      </select></label>}
      <div className="segmented" role="group" aria-label="Item type">
        <button type="button" aria-pressed={prefs.kind === 'issue'} onClick={() => changeContext((old) => ({ ...old, kind: 'issue' }))}>Issues</button>
        <button type="button" aria-pressed={prefs.kind === 'pull-request'} onClick={() => changeContext((old) => ({ ...old, kind: 'pull-request' }))}>Pull requests</button>
      </div>
      <label>Status<select className="field" value={state} onChange={(event) => changeFilters({ state: event.target.value as GitBoardState })}>
        <option value="open">Open</option><option value="closed">Closed</option><option value="all">All</option>
        {prefs.kind === 'pull-request' && <option value="merged">Merged</option>}
      </select></label>
      <label>People<select className="field" value={people} onChange={(event) => changeFilters({ people: event.target.value as GitBoardPeople })}>
        <option value="">Anyone</option><option value="assigned">Assigned to me</option><option value="created">Created by me</option>
        {prefs.kind === 'pull-request' && <option value="review">Review requested</option>}
      </select></label>
      {repo && <GitBoardLabelFilter key={filterKey} cwd={cwd} repo={repo} labels={labelFilter}
        change={(labels) => changeFilters({ labels, label: undefined })} />}
      <label className="git-board-search">Search board<input className="field" type="search" value={queryText} maxLength={512}
        placeholder={all || repo?.host === 'github.com' ? 'Title, number, link or GitHub qualifiers' : 'Title, number or link'}
        onChange={(event) => setQueryText(event.target.value)} /></label>
      <button type="submit" className="btn btn-xs" disabled={!repo && !all}>Search</button>
    </form>
    {browse && <FolderPicker start={cwd} recent={projects.map((project) => project.cwd)} onClose={() => setBrowse(false)} onPick={(path) => {
      changeContext((old) => ({ ...old, project: path }))
      setBrowse(false)
    }} />}
    {!cwd && <p>Choose a project folder to view its issues and pull requests.</p>}
    {cwd && repoResult?.cwd !== cwd && <p role="status">Loading Git remotes…</p>}
    {repoResult?.cwd === cwd && repoResult.error && <p role="alert">{repoResult.error}</p>}
    {repositories?.length === 0 && <p>{repoResult?.gitRoot
      ? 'This repository has no GitHub.com or GitLab.com remote.' : 'No GitHub.com or GitLab.com checkouts in this project folder.'}</p>}
    {(repo || all) && <div className="git-board-content">
      <section className="git-board-list" aria-label="Board results">
        <h3>{repo?.repository ?? 'All repositories'}</h3>
        {listBusy && <p role="status">Loading items…</p>}
        {currentList?.error && <p role="alert">{currentList.error}</p>}
        {currentList?.incomplete && <p role="status">The Git host returned a limited result set.</p>}
        {currentList?.excluded && <details className="git-board-excluded">
          <summary>Excluded repositories ({currentList.excluded.length})</summary>
          <ul>{currentList.excluded.map(({ repository, reason }) => <li key={repositoryKey(repository)}>
            {repository.repository} · {repository.host}{repository.checkout && ` · ${repository.checkout}`}
            <small>{reason === 'unsupported_host' ? 'Only GitHub repositories appear in the combined list.' : 'GitHub could not read this repository.'}</small>
          </li>)}</ul>
        </details>}
        {currentList && !currentList.error && !currentList.items.length && <p>No matching items.</p>}
        <ul>{currentList?.items.map((entry) => {
          const origin = entry.repository ?? repo
          if (!origin) return null
          return <li key={itemKey(entry)}>
            <button type="button" aria-pressed={!linked && itemKey(selected) === itemKey(entry)}
              onClick={() => select({ kind: entry.kind, number: entry.number, repository: entry.repository })}>
              <span>{itemNumber(entry, origin)} {entry.title}</span>
              <small>{entry.repository && `${origin.repository} · `}{entry.state}{entry.author ? ` · ${entry.author}` : ''}</small>
            </button>
          </li>
        })}</ul>
        {currentList?.more && <button type="button" className="btn btn-xs" disabled={listBusy} onClick={() => reload(currentList.page + 1)}>Load more</button>}
      </section>
      {detailRepo && detailKind && detailNumber && <section ref={previewElement} tabIndex={-1} className="git-board-preview" aria-label="Item preview">
        {linked && <div className="git-board-reference-nav">
          <button type="button" className="btn btn-xs" onClick={() => setLinkedTrail((current) => current.slice(0, -1))}>Back to previous item</button>
          {repositoryKey(detailRepo) !== repoKey && <span>{detailRepo.repository}{detailRepo.checkout && ` · ${detailRepo.checkout}`}</span>}
        </div>}
        {!currentDetail && <p role="status">Loading preview…</p>}
        {currentDetail?.error && <p role="alert">{currentDetail.error}</p>}
        {currentDetail?.detail && <ItemPreview key={detailKey} detail={currentDetail.detail} repo={detailRepo} cwd={cwd} root={repoResult?.root ?? cwd}
          refreshing={currentDetail.revision !== detailRevision} refresh={refreshPreview} itemUpdated={itemUpdated} openReference={openReference} />}
      </section>}
    </div>}
  </main>
}

function ItemPreview({ detail, repo, cwd, root, refreshing, refresh, itemUpdated, openReference }: {
  detail: GitBoardDetail; repo: HostedRepository; cwd: string; root: string; refreshing: boolean; refresh: () => void
  itemUpdated: (item: GitBoardItem, peopleChanged?: boolean) => void
  openReference: (reference: GitBoardReference) => boolean
}) {
  const { item } = detail
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [branch, setBranch] = useState<string>()
  const pull = item.kind === 'pull-request'

  const attach = (session: Session) => {
    appendDraft(session.id, item.url)
  }

  const start = async (branchName?: string) => {
    setBusy(true)
    try { await useSessionStore.getState().createSession('native', cwd, branchName, false, false, attach) }
    finally { setBusy(false) }
  }

  const checkout = async (branchName: string) => {
    if (!item.head || refreshing) return
    setBusy(true)
    setError('')
    try {
      await useSessionStore.getState().checkoutPullRequest(cwd, repo, item.number, item.head, branchName, attach)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const openChanges = async (walkthrough: boolean) => {
    setBusy(true)
    setError('')
    try {
      const store = useSessionStore.getState()
      const native = store.sessions.filter((session) => session.agent === 'native' && !session.archivedAt && !session.folderGone && !session.worktree?.removed &&
        (session.cwd === root || session.worktree?.repo === root))
      const existing = native.find((session) => session.id === store.activeId) ?? native.at(-1)
      let target: string | undefined
      const prepare = async (session: Session) => {
        target = session.id
        try {
          const preview = await previewPullRequest(session.id, item.url, new AbortController().signal)
          keepPullRequestView(session.id, { visible: true, url: item.url, preview, previewError: undefined, expanded: [], activityOpen: false, walkthroughOpen: walkthrough })
        } catch (err) {
          keepPullRequestView(session.id, { visible: true, url: item.url, preview: undefined, previewError: describeError(err), expanded: [], activityOpen: false, walkthroughOpen: false })
        }
      }
      if (existing) {
        await prepare(existing)
        await useSessionStore.getState().selectSession(existing.id)
      } else if (!await store.createSession('native', root, undefined, false, false, prepare)) return
      if (useSessionStore.getState().activeId !== target) return
      const layout = useLayoutStore.getState()
      if (layout.focus) layout.toggleFocus()
      if (window.matchMedia('(max-width: 720px)').matches) useSessionStore.getState().setPane('changes')
      else if (layout.dock !== 'changes') layout.toggleDock('changes')
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  return <>
    <GitBoardMetadata detail={detail} repo={repo} cwd={cwd} number={itemNumber(item, repo)} refreshing={refreshing} refresh={refresh} itemUpdated={itemUpdated} />
    {pull && item.baseBranch && <GitBoardBaseBranch cwd={cwd} repo={repo} item={item} editable={detail.permissions.edit === true}
      refreshing={refreshing} refresh={refresh} itemUpdated={itemUpdated} />}
    {pull && <GitBoardBranchUpdate cwd={cwd} repo={repo} detail={detail} refreshing={refreshing} refresh={refresh} />}
    <GitBoardLabelEditor item={item} cwd={cwd} repo={repo} editable={detail.permissions.labels === true} refreshing={refreshing} itemUpdated={itemUpdated} />
    <GitBoardPeopleEditor item={item} cwd={cwd} repo={repo} role="assignees" editable={!pull && detail.permissions.assignees === true}
      refreshing={refreshing} itemUpdated={(updated) => itemUpdated(updated, true)} />
    <GitBoardPeopleEditor item={item} cwd={cwd} repo={repo} role="reviewers" editable={pull && item.state === 'open' && detail.permissions.reviewers === true}
      refreshing={refreshing} itemUpdated={(updated) => itemUpdated(updated, true)} />
    <div className="git-board-actions">
      {pull && <><button type="button" className="btn btn-xs" disabled={busy} onClick={() => void openChanges(false)}>Open changes</button>
        <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void openChanges(true)}>Walkthrough</button>
        {item.head && !repo.checkout && <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setBranch(branch === undefined
          ? `${repo.host === 'github.com' ? 'pr' : 'mr'}-${item.number}` : undefined)}>Check out in worktree</button>}</>}
      <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void start()}>New Native session</button>
      {!pull && !repo.checkout && <button type="button" className="btn btn-xs" disabled={busy} onClick={() => setBranch(branch === undefined ? `issue-${item.number}` : undefined)}>Start in worktree</button>}
    </div>
    {branch !== undefined && <form className="git-board-actions" onSubmit={(event) => {
      event.preventDefault()
      if (branch.trim() && !busy && !refreshing) {
        if (pull) void checkout(branch.trim())
        else void start(branch.trim())
      }
    }}>
      <label>Branch<input className="field" value={branch} onChange={(event) => setBranch(event.target.value)} /></label>
      <button type="submit" className="btn btn-xs" disabled={busy || refreshing || !branch.trim() || (pull && !item.head)}>Create worktree</button>
      {pull && <>
        <button type="button" className="btn btn-ghost btn-xs" disabled={busy || refreshing} onClick={() => { setError(''); refresh() }}>Refresh preview</button>
        {item.head && <code title={item.head}>{item.head.slice(0, 12)}</code>}
      </>}
    </form>}
    {error && <p role="alert">{error}</p>}
    {item.body && <div className="md git-board-description"><ReactMarkdown remarkPlugins={[remarkGfm]} components={boardMarkdown} skipHtml>{item.body}</ReactMarkdown></div>}
    {detail.checks && <GitBoardChecks checks={detail.checks} refreshing={refreshing} refresh={refresh} />}
    <GitBoardActivity cwd={cwd} repo={repo} item={item} refreshing={refreshing} refresh={refresh} openReference={openReference} />
    {pull && <GitBoardMerge cwd={cwd} repo={repo} detail={detail} refreshing={refreshing} refresh={refresh} itemUpdated={itemUpdated} />}
  </>
}
