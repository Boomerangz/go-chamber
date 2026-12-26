import { useMemo, useState } from 'react'
import { ApiError, gitBoardDiscussionAPI, type GitBoardDiscussionInput, type GitBoardItem, type GitBoardReference, type HostedRepository,
  type PullRequestActivityItem, type PullRequestPublicationAction, type PullRequestPublicationReceipt } from '../../lib/api'
import { describeError } from '../../stores/notices'
import { HostedActivity } from '../changes/PullRequestActivity'

interface Props {
  cwd: string
  repo: HostedRepository
  item: GitBoardItem
  refreshing: boolean
  refresh: () => void
  openReference: (reference: GitBoardReference) => boolean
}

type DiscussionAPI = ReturnType<typeof gitBoardDiscussionAPI>
type Draft = { input: GitBoardDiscussionInput; receipt?: PullRequestPublicationReceipt; afterVerdict?: boolean }

function storedDraft(key: string): Draft | undefined {
  try {
    const raw = sessionStorage.getItem(key)
    return raw ? JSON.parse(raw) as Draft : undefined
  } catch { return undefined }
}

export default function GitBoardActivity({ cwd, repo, item, refreshing, refresh, openReference }: Props) {
  const { kind, number } = item
  const api = useMemo(() => gitBoardDiscussionAPI(cwd, repo, { kind, number }), [cwd, repo, kind, number])
  return <HostedActivity label="Activity" revision={0} read={api.activity} change={api.change} repository={repo} openReference={openReference}
    reply={(thread, close, published) => <DiscussionComposer key={thread.id} item={item} api={api} refreshing={refreshing} refresh={refresh}
      thread={thread} close={close} published={(entry) => { published(entry); close() }} />}
    compose={(canComment, published) => canComment && <DiscussionComposer item={item} api={api} refreshing={refreshing} refresh={refresh}
      published={published} />} />
}

function DiscussionComposer({ item, api, refreshing, refresh, thread, close, published }: {
  item: GitBoardItem
  api: DiscussionAPI
  refreshing: boolean
  refresh: () => void
  thread?: PullRequestActivityItem
  close?: () => void
  published: (entry?: PullRequestActivityItem) => void
}) {
  const storageKey = `gc.board-publication:${item.url}:${thread?.id ?? 'comment'}`
  const [draft, setDraft] = useState(() => storedDraft(storageKey))
  const [text, setText] = useState(draft?.input.body ?? '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const receipt = draft?.receipt
  const waiting = Boolean(draft && (!receipt || receipt.status === 'pending'))
  const partial = receipt?.status === 'partial'
  const afterVerdict = partial || draft?.afterVerdict === true
  const checkHost = receipt?.status === 'unknown' || (partial && !receipt.canRetryComment)
  const stale = receipt?.status === 'stale' && draft?.input.head === item.head
  const canReview = !thread && item.kind === 'pull-request' && item.state === 'open' && !!item.head && !afterVerdict && !checkHost && !waiting
  const body = text.trim()
  const tooLong = new TextEncoder().encode(body).length > 32 * 1024
  const canSend = !busy && !waiting && !checkHost && !tooLong

  const saveDraft = (next?: Draft) => {
    setDraft(next)
    try {
      const status = next?.receipt?.status
      if (next && (!status || status === 'pending' || status === 'unknown' || status === 'partial' || next.afterVerdict)) {
        sessionStorage.setItem(storageKey, JSON.stringify(next))
      } else sessionStorage.removeItem(storageKey)
    } catch { /* The current form still works without storage. */ }
  }

  const send = async (action: PullRequestPublicationAction) => {
    if (busy || (!waiting && (!canSend || (!body && action !== 'approve') || (action !== 'comment' && (!canReview || refreshing || stale))))) return
    const input = waiting && draft ? draft.input : {
      key: Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join(''),
      action, body, head: action === 'comment' ? undefined : item.head, comment: thread?.id, discussion: thread?.discussion,
    }
    setBusy(true)
    setError('')
    saveDraft({ input, afterVerdict })
    try {
      const result = waiting ? await api.status(input.key) : await api.publish(input)
      if (result.status === 'published') {
        setText('')
        saveDraft()
        published(result.activity)
      } else {
        saveDraft({ input, receipt: result, afterVerdict })
        if (result.status === 'not-started') setError('No publication was recorded. Try sending again.')
        if (result.status === 'partial') published()
      }
    } catch (err) {
      if (err instanceof ApiError && err.status < 500 && !waiting) {
        saveDraft(afterVerdict ? { input, receipt: { status: 'rejected' }, afterVerdict } : undefined)
      }
      setError(describeError(err))
    } finally { setBusy(false) }
  }

  return <form className="git-board-editor" aria-label={thread ? 'Reply in thread' : 'Publish to Git host'} onSubmit={(event) => {
    event.preventDefault()
    if (!waiting) void send('comment')
  }} onKeyDown={(event) => {
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) { event.preventDefault(); event.currentTarget.requestSubmit() }
  }}>
    {thread && <p>Reply to {thread.author ?? 'comment'}</p>}
    <label>{thread ? 'Reply text' : 'Comment text'}
      <textarea className="field" rows={4} value={text} disabled={busy || waiting || checkHost} onChange={(event) => setText(event.target.value)} />
    </label>
    {tooLong && <p role="alert">Comment text exceeds 32 KiB.</p>}
    {error && <p role="alert">{error}</p>}
    {(receipt?.status === 'rejected' || (receipt?.status === 'stale' && stale)) && <p role="alert">{receipt.message}</p>}
    {checkHost && <p role="alert">{receipt?.status === 'unknown' ? 'The Git host did not confirm publication.' : receipt?.message}
      {' '}Check <a className="act-link" href={item.url} target="_blank" rel="noopener noreferrer">the item on its host</a> before sending again.</p>}
    {afterVerdict && <p role="status">Verdict published. {partial && receipt.message}</p>}
    <div className="git-board-actions">
      {waiting ? <button type="button" className="btn btn-xs" disabled={busy} onClick={() => void send('comment')}>Check publication</button>
        : checkHost ? <button type="button" className="btn btn-xs" onClick={() => {
          saveDraft(afterVerdict && draft ? { ...draft, afterVerdict, receipt: { status: 'partial', canRetryComment: true } } : undefined)
        }}>Prepare new publication</button>
          : <button type="submit" className="btn btn-primary btn-xs" disabled={!canSend || !body}>
            {thread ? 'Send reply' : afterVerdict ? 'Publish comment only' : 'Comment'}</button>}
      {canReview && <>
        <button type="button" className="btn btn-xs" disabled={!canSend || refreshing || stale} onClick={() => void send('approve')}>Approve</button>
        <button type="button" className="btn btn-xs" disabled={!canSend || refreshing || stale || !body} onClick={() => void send('request-changes')}>Request changes</button>
        <code title={item.head} aria-label="Review commit">{item.head?.slice(0, 12)}</code>
      </>}
      {stale && <button type="button" className="btn btn-xs" disabled={busy || refreshing} onClick={refresh}>Refresh preview</button>}
      {close && <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={close}>Cancel</button>}
    </div>
  </form>
}
