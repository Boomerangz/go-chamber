import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { updateGitBoardBranch, type GitBoardBranchUpdate as Update, type GitBoardDetail, type HostedRepository } from '../../lib/api'
import { describeError } from '../../stores/notices'

export default function GitBoardBranchUpdate({ cwd, repo, detail, refreshing, refresh }: {
  cwd: string
  repo: HostedRepository
  detail: GitBoardDetail
  refreshing: boolean
  refresh: () => void
}) {
  const { item, permissions } = detail
  const github = repo.host === 'github.com'
  const host = github ? 'GitHub' : 'GitLab'
  const [confirmation, setConfirmation] = useState<Update>()
  const [started, setStarted] = useState<Update>()
  const canUpdate = permissions.updateBranch && item.state === 'open' && !item.draft && !!item.head && !!item.baseBranch
  const pending = started && started.head === item.head && started.baseBranch === item.baseBranch
  const close = () => setConfirmation(undefined)
  const refreshPreview = () => { close(); setStarted(undefined); refresh() }
  const open = (method: Update['method']) => {
    if (item.head && item.baseBranch) setConfirmation({ method, head: item.head, baseBranch: item.baseBranch })
  }
  const start = async (input: Update) => {
    await updateGitBoardBranch(cwd, repo, item, input)
    setStarted(input)
    close()
  }
  return <>
    {canUpdate && <div className="git-board-actions">
      {github && <button type="button" className="btn btn-xs" disabled={refreshing || pending} onClick={() => open('update')}>Update branch</button>}
      <button type="button" className="btn btn-xs" disabled={refreshing || pending} onClick={() => open('rebase')}>Rebase onto base</button>
    </div>}
    {pending && <p className="git-board-actions">
      <span role="status">{started.method === 'rebase' ? 'Rebase' : 'Branch update'} started on {host}.</span>
      <button type="button" className="btn btn-xs" disabled={refreshing} onClick={refreshPreview}>Refresh preview</button>
    </p>}
    {confirmation && <BranchUpdateDialog input={confirmation} headBranch={item.headBranch} close={close} refresh={refreshPreview} start={start}
      stale={refreshing || !canUpdate || confirmation.head !== item.head || confirmation.baseBranch !== item.baseBranch} />}
  </>
}

function BranchUpdateDialog({ input, headBranch, stale, start, close, refresh }: {
  input: Update
  headBranch?: string
  stale: boolean
  start: (input: Update) => Promise<void>
  close: () => void
  refresh: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const rebase = input.method === 'rebase'

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const confirm = async () => {
    if (saving || stale || error) return
    setSaving(true)
    try { await start(input) } catch (err) { setError(describeError(err)) } finally { setSaving(false) }
  }

  return createPortal(<dialog className="fork-dialog git-board-confirm-dialog" ref={dialog} aria-label="Update source branch"
    onCancel={(event) => { event.preventDefault(); if (!saving) close() }}>
    <form onSubmit={(event) => { event.preventDefault(); void confirm() }}>
      <h3>{rebase ? 'Rebase onto base' : 'Update branch'}</h3>
      <p><code>{headBranch ? `${headBranch} → ` : ''}{input.baseBranch}</code> · <code title={input.head}>{input.head.slice(0, 12)}</code></p>
      {rebase && <p>Rebase rewrites the source branch on the Git host.</p>}
      {(error || stale) && <p role="alert">{error || 'The preview changed. Refresh it before updating the source branch.'}</p>}
      <div className="fork-dialog-actions">
        <button type="button" className="btn btn-ghost" disabled={saving} autoFocus onClick={close}>Cancel</button>
        {(error || stale) && <button type="button" className="btn" disabled={saving} onClick={refresh}>Refresh preview</button>}
        <button type="submit" className="btn btn-primary" disabled={saving || stale || !!error}>
          {saving ? 'Starting…' : rebase ? 'Confirm rebase' : 'Confirm update'}
        </button>
      </div>
    </form>
  </dialog>, document.body)
}
