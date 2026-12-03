import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { updateGitBoardItem, type GitBoardDetail, type GitBoardItem, type GitBoardMergeMethod, type GitBoardUpdate, type HostedRepository } from '../../lib/api'
import { describeError } from '../../stores/notices'

const methodLabels: Record<GitBoardMergeMethod, string> = {
  merge: 'Create a merge commit', squash: 'Squash and merge', rebase: 'Rebase', project: 'Use project settings', queue: 'Use merge queue settings',
}

const confirmations = {
  merge: { heading: 'Confirm merge', action: 'Confirm merge' },
  enqueue: { heading: 'Confirm merge queue entry', action: 'Confirm queue entry' },
  dequeue: { heading: 'Confirm removal from queue', action: 'Confirm removal' },
  'auto-merge': { heading: 'Confirm auto-merge', action: 'Confirm auto-merge' },
  'cancel-auto-merge': { heading: 'Confirm auto-merge cancellation', action: 'Confirm cancellation' },
} as const

type Operation = keyof typeof confirmations

interface Confirmation {
  operation: Operation
  item: GitBoardItem
  baseBranch: string
  head: string
  methods: GitBoardMergeMethod[]
}

export default function GitBoardMerge({ cwd, repo, detail, refreshing, refresh, itemUpdated }: {
  cwd: string
  repo: HostedRepository
  detail: GitBoardDetail
  refreshing: boolean
  refresh: () => void
  itemUpdated: (item: GitBoardItem) => void
}) {
  const [confirmation, setConfirmation] = useState<Confirmation>()
  const { item, mergeMethods, permissions } = detail
  const state = item.mergeState
  const queued = state?.queued
  const scheduled = state?.autoMergeAt
  const canSchedule = item.state === 'open' && !item.draft && !queued && !scheduled && !!mergeMethods?.length
  const queueRequired = mergeMethods?.includes('queue')
  const open = (operation: Operation) => {
    if (item.head && item.baseBranch) {
      setConfirmation({ operation, item, head: item.head, baseBranch: item.baseBranch, methods: mergeMethods ?? [] })
    }
  }
  const close = () => setConfirmation(undefined)
  return <>
    {queued && <div className="git-board-merge git-board-actions">
      <span role="status">In merge queue{state.queuePosition ? ` · Position ${state.queuePosition}` : ''}</span>
      {permissions.manageMerge && state.queueEntry &&
        <button type="button" className="btn btn-xs" disabled={refreshing} onClick={() => open('dequeue')}>Remove from queue</button>}
      <button type="button" className="btn btn-xs" disabled={refreshing} onClick={refresh}>Refresh merge status</button>
    </div>}
    {!queued && scheduled && <div className="git-board-merge git-board-actions">
      <span role="status">Auto-merge on</span>
      {permissions.manageMerge && <button type="button" className="btn btn-xs" disabled={refreshing} onClick={() => open('cancel-auto-merge')}>Cancel auto-merge</button>}
      <button type="button" className="btn btn-xs" disabled={refreshing} onClick={refresh}>Refresh merge status</button>
    </div>}
    {canSchedule && <div className="git-board-merge git-board-actions">
      <button type="button" className="btn btn-xs" disabled={refreshing} onClick={() => open(queueRequired ? 'enqueue' : 'merge')}>
        {queueRequired ? 'Add to merge queue' : 'Merge'}
      </button>
      {permissions.autoMerge && <button type="button" className="btn btn-xs" disabled={refreshing} onClick={() => open('auto-merge')}>Enable auto-merge</button>}
    </div>}
    {confirmation && <MergeDialog confirmation={confirmation} cwd={cwd} repo={repo}
      stale={refreshing || confirmation.head !== item.head || confirmation.baseBranch !== item.baseBranch || item.state !== 'open' ||
        confirmation.item.draft !== item.draft || confirmation.item.mergeState?.queueEntry !== state?.queueEntry ||
        confirmation.item.mergeState?.autoMergeAt !== scheduled}
      close={close} refresh={() => { close(); refresh() }} itemUpdated={(updated) => { close(); itemUpdated(updated) }} />}
  </>
}

function MergeDialog({ confirmation, cwd, repo, stale, close, refresh, itemUpdated }: {
  confirmation: Confirmation
  cwd: string
  repo: HostedRepository
  stale: boolean
  close: () => void
  refresh: () => void
  itemUpdated: (item: GitBoardItem) => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const { operation, item, head, baseBranch, methods } = confirmation
  const labels = confirmations[operation]
  const chooseMethod = operation === 'merge' || operation === 'auto-merge'
  const preferenceKey = `gc.gitBoard.mergeMethod:${repo.url}`
  const [method, setMethod] = useState(() => {
    let saved: string | null = null
    try { saved = localStorage.getItem(preferenceKey) } catch { /* Storage is optional. */ }
    return methods.find((choice) => choice === saved) ?? methods[0]
  })
  const [saving, setSaving] = useState(false)
  const [failure, setFailure] = useState('')

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const merge = async () => {
    if (saving || stale || failure) return
    const ref = { head, baseBranch }
    let change: GitBoardUpdate
    if (operation === 'dequeue' && item.mergeState?.queueEntry) {
      change = { action: 'dequeue', queueEntry: item.mergeState.queueEntry, ...ref }
    } else if (operation === 'cancel-auto-merge' && item.mergeState?.autoMergeAt) {
      change = { action: 'cancel-auto-merge', autoMergeAt: item.mergeState.autoMergeAt, ...ref }
    } else if (operation === 'enqueue') {
      change = { action: 'merge', mergeMethod: 'queue', ...ref }
    } else if (chooseMethod && method) {
      change = { action: operation, mergeMethod: method, ...ref }
    } else return
    setSaving(true)
    try {
      const updated = await updateGitBoardItem(cwd, repo, item, change)
      if (chooseMethod && method && method !== 'queue') {
        try { localStorage.setItem(preferenceKey, method) } catch { /* Storage is optional. */ }
      }
      itemUpdated(updated)
    } catch (err) {
      setFailure(describeError(err))
    } finally {
      setSaving(false)
    }
  }

  return createPortal(
    <dialog className="fork-dialog git-board-confirm-dialog" ref={dialog} aria-label={labels.heading}
      onCancel={(event) => { event.preventDefault(); if (!saving) close() }}>
      <form onSubmit={(event) => { event.preventDefault(); void merge() }}>
        <h3>{labels.heading}</h3>
        <p>{item.title}</p>
        <p><code>{item.headBranch ? `${item.headBranch} → ` : ''}{baseBranch}</code> · <code title={head}>{head.slice(0, 12)}</code></p>
        {operation === 'enqueue' && <p>{methodLabels.queue}</p>}
        {operation === 'auto-merge' && <p>GitHub will merge this pull request once its requirements are met.</p>}
        {chooseMethod && method && (method === 'project' || method === 'queue' ? <p>{methodLabels[method]}</p> : <label>Merge method
          <select className="field" value={method} disabled={saving || !!failure || stale}
            onChange={(event) => {
              const selected = methods.find((choice) => choice === event.target.value)
              if (selected) setMethod(selected)
            }}>
            {methods.map((choice) => <option key={choice} value={choice}>{methodLabels[choice]}</option>)}
          </select>
        </label>)}
        {(failure || stale) && <p role="alert">{failure || 'The preview changed. Refresh it before merging.'}</p>}
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" disabled={saving} autoFocus onClick={close}>Cancel</button>
          {(failure || stale) && <button type="button" className="btn" disabled={saving} onClick={refresh}>Refresh preview</button>}
          <button type="submit" className="btn btn-primary" disabled={saving || !!failure || stale}>{saving ? 'Saving…' : labels.action}</button>
        </div>
      </form>
    </dialog>, document.body,
  )
}
