import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { gitBoardBranches, updateGitBoardItem, type GitBoardItem, type HostedRepository } from '../../lib/api'
import { describeError } from '../../stores/notices'

interface Props {
  cwd: string
  repo: HostedRepository
  item: GitBoardItem
  editable: boolean
  refreshing: boolean
  refresh: () => void
  itemUpdated: (item: GitBoardItem) => void
}

export default function GitBoardBaseBranch({ cwd, repo, item, editable, refreshing, refresh, itemUpdated }: Props) {
  const [base, setBase] = useState<string>()
  const close = () => setBase(undefined)
  return <>
    <p className="git-board-base">
      <code>{item.headBranch ? `${item.headBranch} → ` : ''}{item.baseBranch}</code>
      {editable && item.state === 'open' &&
        <button type="button" className="btn btn-xs" disabled={refreshing} onClick={() => setBase(item.baseBranch)}>Change base branch</button>}
    </p>
    {base && <BranchPicker cwd={cwd} repo={repo} item={item} base={base}
      stale={refreshing || !editable || item.baseBranch !== base || item.state !== 'open'}
      close={close} refresh={() => { close(); refresh() }} saved={(updated) => { close(); itemUpdated(updated) }} />}
  </>
}

function BranchPicker({ cwd, repo, item, base, stale, close, refresh, saved }: Pick<Props, 'cwd' | 'repo' | 'item' | 'refresh'> & {
  base: string
  stale: boolean
  close: () => void
  saved: (item: GitBoardItem) => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [page, setPage] = useState(1)
  const [catalog, setCatalog] = useState({ page: 0, branches: [] as string[], more: false, error: '' })
  const [saving, setSaving] = useState(false)
  const [failure, setFailure] = useState('')
  const [retry, setRetry] = useState(0)
  const { number, kind } = item
  const loading = page !== catalog.page && !catalog.error

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void gitBoardBranches(cwd, repo, { number, kind }, page, controller.signal).then((result) => {
      if (!controller.signal.aborted) setCatalog((old) => ({
        page, branches: [...new Set([...old.branches, ...result.branches])], more: result.more, error: '',
      }))
    }).catch((err: unknown) => {
      if (!controller.signal.aborted) setCatalog((old) => ({ ...old, error: describeError(err) }))
    })
    return () => controller.abort()
  }, [cwd, repo, number, kind, page, retry])

  const select = async (targetBranch: string) => {
    if (stale || saving || failure) return
    setSaving(true)
    try {
      saved(await updateGitBoardItem(cwd, repo, item, { action: 'retarget', baseBranch: base, targetBranch }))
    } catch (err) {
      setFailure(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  return createPortal(<dialog ref={dialog} className="fork-dialog git-board-branch-dialog" aria-label="Change base branch"
    onCancel={(event) => { event.preventDefault(); if (!saving) close() }}>
    <h3>Change base branch</h3>
    {loading && <p role="status">Loading branches…</p>}
    {catalog.error && <p role="alert">{catalog.error}</p>}
    {(failure || stale) && <p role="alert">{failure || 'The preview changed. Refresh it before retargeting.'}</p>}
    <ul aria-label="Repository branches">
      {catalog.branches.filter((name) => name !== base).map((name) => <li key={name}>
        <button type="button" className="btn btn-ghost btn-xs" disabled={stale || saving || !!failure} onClick={() => void select(name)}>{name}</button>
      </li>)}
    </ul>
    {!catalog.branches.length && !catalog.more && !loading && !catalog.error && <p>No other branches.</p>}
    <div className="fork-dialog-actions">
      {catalog.error && <button type="button" className="btn btn-xs" disabled={saving} onClick={() => {
        setCatalog((old) => ({ ...old, error: '' })); setRetry((stamp) => stamp + 1)
      }}>Retry loading branches</button>}
      {catalog.more && !catalog.error && <button type="button" className="btn btn-xs" disabled={loading || saving || stale || !!failure}
        onClick={() => setPage((current) => current + 1)}>Load more branches</button>}
      {(failure || stale) && <button type="button" className="btn btn-xs" disabled={saving} onClick={refresh}>Refresh preview</button>}
      <button type="button" className="btn btn-ghost btn-xs" disabled={saving} onClick={close}>Cancel</button>
    </div>
  </dialog>, document.body)
}
