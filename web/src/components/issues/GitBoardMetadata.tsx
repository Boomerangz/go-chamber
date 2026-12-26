import { useState } from 'react'
import { ApiError, updateGitBoardItem, type GitBoardDetail, type GitBoardItem, type GitBoardUpdate, type HostedRepository } from '../../lib/api'
import { describeError } from '../../stores/notices'

interface Props {
  detail: GitBoardDetail
  cwd: string
  repo: HostedRepository
  number: string
  refreshing: boolean
  refresh: () => void
  itemUpdated: (item: GitBoardItem) => void
}

export default function GitBoardMetadata({ detail, cwd, repo, number, refreshing, refresh, itemUpdated }: Props) {
  const { item, permissions, editRevision } = detail
  const github = repo.host === 'github.com'
  const noun = item.kind === 'issue' ? 'issue' : github ? 'pull request' : 'merge request'
  const [draft, setDraft] = useState<{ title: string; body: string; revision: string }>()
  const [statusOpen, setStatusOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [failure, setFailure] = useState<{ message: string; refresh: boolean }>()
  const busy = saving || refreshing
  const stale = !!draft && draft.revision !== editRevision
  const canEdit = permissions.edit && editRevision
  const canClose = permissions.close && item.state === 'open'
  const canReopen = permissions.reopen && item.state === 'closed'
  const canChangeDraft = permissions.edit && item.kind === 'pull-request' && item.state === 'open'
  const stateLabel = item.state === 'open' ? (item.draft ? 'Draft' : 'Open') : item.state === 'merged' ? 'Merged'
    : item.stateReason === 'completed' ? 'Closed as completed' : item.stateReason === 'not_planned' ? 'Closed as not planned' : 'Closed'

  const save = async (change: GitBoardUpdate) => {
    if (busy) return
    setSaving(true)
    setFailure(undefined)
    setStatusOpen(false)
    try {
      const updated = await updateGitBoardItem(cwd, repo, item, change)
      if (change.action === 'edit') setDraft(undefined)
      itemUpdated(updated)
    } catch (err) {
      setFailure({ message: describeError(err), refresh: err instanceof ApiError && (err.status === 409 || err.status >= 500) })
    } finally {
      setSaving(false)
    }
  }

  const edit = () => {
    if (!canEdit) return
    setFailure(undefined)
    setStatusOpen(false)
    setDraft({ title: item.title, body: item.body ?? '', revision: canEdit })
  }
  const cancel = () => { setFailure(undefined); setDraft(undefined) }

  return <>
    <header>
      <h3>{item.title}</h3>
      <div className="git-board-actions">
        {!!canEdit && !draft && <button type="button" className="btn btn-xs" disabled={busy} onClick={edit}>Edit title and description</button>}
        <a className="act-link" href={item.url} target="_blank" rel="noopener noreferrer">View on {github ? 'GitHub' : 'GitLab'}</a>
      </div>
    </header>
    <p className="git-board-actions">
      <span>{number}{item.author ? ` · ${item.author}` : ''}</span>
      {!draft && (canClose || canReopen || canChangeDraft)
        ? <button type="button" className="btn btn-xs" aria-label="Change status" aria-expanded={statusOpen} disabled={busy}
          onClick={() => setStatusOpen(!statusOpen)}>{stateLabel}</button>
        : <span>{stateLabel}</span>}
    </p>
    {statusOpen && !draft && <div className="git-board-actions" role="group" aria-label="Status actions">
      {canChangeDraft && <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void save({ action: item.draft ? 'ready' : 'draft' })}>
        {item.draft ? 'Ready for review' : 'Convert to draft'}
      </button>}
      {canClose && (github && noun === 'issue' ? <>
        <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void save({ action: 'close', reason: 'completed' })}>Close as completed</button>
        <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void save({ action: 'close', reason: 'not_planned' })}>Close as not planned</button>
      </> : <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void save({ action: 'close' })}>Close {noun}</button>)}
      {canReopen && <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void save({ action: 'reopen' })}>Reopen {noun}</button>}
    </div>}
    {draft && <form className="git-board-editor" onSubmit={(event) => {
      event.preventDefault()
      if (!stale && canEdit && draft.title.trim()) void save({ action: 'edit', ...draft })
    }} onKeyDown={(event) => {
      if (event.key === 'Escape' && !busy) { event.stopPropagation(); cancel() }
      if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) { event.preventDefault(); event.currentTarget.requestSubmit() }
    }}>
      <label>Title<input className="field" autoFocus value={draft.title} required maxLength={255} disabled={busy}
        onChange={(event) => setDraft({ ...draft, title: event.target.value })} /></label>
      <label>Description<textarea className="field" rows={5} value={draft.body} disabled={busy}
        onChange={(event) => setDraft({ ...draft, body: event.target.value })} /></label>
      <div className="git-board-actions">
        <button type="submit" className="btn btn-xs" disabled={busy || stale || !canEdit || !draft.title.trim()}>Save changes</button>
        <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={cancel}>Cancel</button>
        {stale && canEdit && <button type="button" className="btn btn-xs" disabled={busy} onClick={() => {
          setDraft({ ...draft, revision: canEdit }); setFailure(undefined)
        }}>Keep my draft</button>}
      </div>
    </form>}
    {failure && <div className="git-board-actions"><p role="alert">{failure.message}</p>
      {failure.refresh && <button type="button" className="btn btn-xs" disabled={busy} onClick={refresh}>Refresh preview</button>}
    </div>}
  </>
}
