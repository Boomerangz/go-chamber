import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import ReactMarkdown, { type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { changePullRequestComment, pullRequestActivity, type GitBoardReference, type HostedActivityPage, type HostedRepository, type PullRequestActivityItem } from '../../lib/api'
import { describeError } from '../../stores/notices'
import PullRequestPublicationDialog from './PullRequestPublicationDialog'

type CommentAction = { item: PullRequestActivityItem; deleting: boolean }
type ChangeComment = (comment: string, version: string, body?: string) => Promise<PullRequestActivityItem | undefined>
type Published = (item?: PullRequestActivityItem) => void

const verdictLabels: Record<string, string> = {
  approved: 'Approved', changes_requested: 'Requested changes', commented: 'Reviewed', dismissed: 'Review dismissed',
}

const activityMarkdown: Components = {
  img: ({ alt }) => <>{alt}</>,
  a: ({ href, children }) => <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>,
}

function mergeActivity(current: PullRequestActivityItem[], incoming: PullRequestActivityItem[]): PullRequestActivityItem[] {
  const items = new Map(current.map((item) => [item.id, item]))
  for (const item of incoming) items.set(item.id, item)
  return [...items.values()].sort((a, b) => Date.parse(a.date) - Date.parse(b.date))
}

function groupCommits(items: PullRequestActivityItem[]): PullRequestActivityItem[][] {
  const groups: PullRequestActivityItem[][] = []
  for (const item of items) {
    const previous = groups.at(-1)
    if (item.kind === 'commit' && previous?.[0]?.kind === 'commit') previous.push(item)
    else groups.push([item])
  }
  return groups
}

export default function PullRequestActivity({ sessionId, url, revision }: { sessionId: string; url: string; revision: number }) {
  const read = useCallback((page: number, signal: AbortSignal) => pullRequestActivity(sessionId, url, page, signal), [sessionId, url])
  return <HostedActivity label="Pull request activity" revision={revision} read={read}
    change={(comment, version, body) => changePullRequestComment(sessionId, url, comment, version, body)}
    reply={(item, onClose, onPublished) => <PullRequestPublicationDialog sessionId={sessionId} url={url} replyTo={item}
      onClose={onClose} onPublished={onPublished} />} />
}

export function HostedActivity({ label, revision, read, change, reply, compose, repository, openReference }: {
  label: string
  revision: number
  read: (page: number, signal: AbortSignal) => Promise<HostedActivityPage>
  change: ChangeComment
  reply: (item: PullRequestActivityItem, onClose: () => void, onPublished: Published) => ReactNode
  compose?: (canComment: boolean, onPublished: Published) => ReactNode
  repository?: HostedRepository
  openReference?: (reference: GitBoardReference) => boolean
}) {
  const [items, setItems] = useState<PullRequestActivityItem[]>([])
  const [page, setPage] = useState(0)
  const [more, setMore] = useState(false)
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [comment, setComment] = useState<CommentAction>()
  const [replyTo, setReplyTo] = useState<PullRequestActivityItem>()
  const [canComment, setCanComment] = useState(false)
  const [refreshCount, setRefreshCount] = useState(0)
  const pending = useRef<AbortController>(null)

  const load = useCallback(async (number: number) => {
    pending.current?.abort()
    const controller = new AbortController()
    pending.current = controller
    setBusy(true)
    setError('')
    try {
      const result = await read(number, controller.signal)
      if (controller.signal.aborted) return
      setItems((current) => mergeActivity(number === 1 ? [] : current, result.items))
      setPage(number)
      setMore(result.more)
      setCanComment(result.canComment === true)
    } catch (err) {
      if (!controller.signal.aborted) setError(describeError(err))
    } finally {
      if (!controller.signal.aborted) setBusy(false)
    }
  }, [read])

  useEffect(() => {
    let live = true
    queueMicrotask(() => { if (live) void load(1) })
    return () => { live = false; pending.current?.abort() }
  }, [load, revision, refreshCount])

  const parents = new Set(items.map(({ id }) => id))
  const replies = new Map<string, PullRequestActivityItem[]>()
  const timeline = items.filter((item) => {
    if (!item.parent || !parents.has(item.parent)) return true
    const thread = replies.get(item.parent) ?? []
    thread.push(item)
    replies.set(item.parent, thread)
    return false
  })

  const renderItem = (item: PullRequestActivityItem, children?: PullRequestActivityItem[]) => <li key={item.id}>
    <div className="hosted-activity-meta">
      {item.author && <strong>{item.author}</strong>}
      {item.kind === 'review' && <span>{verdictLabels[item.verdict ?? ''] ?? 'Reviewed'}</span>}
      {item.commit && <code title={item.commit}>{item.commit.slice(0, 8)}</code>}
      {item.url ? <a className="act-link" href={item.url} target="_blank" rel="noopener noreferrer" aria-label="View activity on Git host">
        <time dateTime={item.date}>{new Date(item.date).toLocaleString()}</time>
      </a> : item.reference && <time dateTime={item.date}>{new Date(item.date).toLocaleString()}</time>}
    </div>
    {item.path && <code className="hosted-activity-path">{item.path}{item.line ? `:${item.line}` : ''}</code>}
    {item.body && (item.kind === 'commit' || item.kind === 'event' ? <p>{item.body}
      {item.reference && <ActivityReference reference={item.reference} repository={repository} open={openReference} />}
    </p> : <div className="md">
      <ReactMarkdown remarkPlugins={[remarkGfm]} skipHtml components={activityMarkdown}>{item.body}</ReactMarkdown>
    </div>)}
    {(item.canReply || item.version) && <div className="walkthrough-actions">
      {item.canReply && <button type="button" className="btn btn-ghost btn-xs" onClick={() => setReplyTo(item)}>Reply</button>}
      {item.version && <>
      <button type="button" className="btn btn-ghost btn-xs" onClick={() => setComment({ item, deleting: false })}>Edit</button>
      <button type="button" className="btn btn-ghost btn-xs" onClick={() => setComment({ item, deleting: true })}>Delete</button>
      </>}
    </div>}
    {!!children?.length && <ol aria-label="Replies">{children.map((child) => renderItem(child))}</ol>}
  </li>

  const published = (item?: PullRequestActivityItem) => {
    if (item) setItems((current) => mergeActivity(current, [item]))
    else setRefreshCount((current) => current + 1)
  }

  return <section className="hosted-activity" aria-label={label}>
    <header><h3>Activity</h3><button type="button" className="btn btn-xs" disabled={busy || !!comment || !!replyTo} onClick={() => void load(1)}>Refresh activity</button></header>
    {busy && <p role="status">Loading activity…</p>}
    {error && <p role="alert" className="diff-error">{error}</p>}
    {!items.length && page > 0 && !more && <p>No activity</p>}
    {!!items.length && <ol className="hosted-activity-items">
      {groupCommits(timeline).map((group) => group.length === 1 ? renderItem(group[0]!, replies.get(group[0]!.id)) : (
        <li key={group[0]!.id}><details><summary>{group.length} commits</summary><ol>{group.map((item) => renderItem(item))}</ol></details></li>
      ))}
    </ol>}
    {more && <button type="button" className="btn btn-xs" disabled={busy || !!comment || !!replyTo} onClick={() => void load(page + 1)}>Load more activity</button>}
    {replyTo && reply(replyTo, () => setReplyTo(undefined), published)}
    {compose?.(canComment, published)}
    {comment && <CommentDialog change={change} action={comment} onClose={() => setComment(undefined)} onSaved={(updated) => {
      const id = comment.item.id
      setItems((current) => updated ? current.map((item) => item.id === id ? { ...item, body: updated.body, version: updated.version } : item)
        : current.filter((item) => item.id !== id))
      setComment(undefined)
    }} />}
  </section>
}

function ActivityReference({ reference, repository, open }: {
  reference: GitBoardReference
  repository?: HostedRepository
  open?: (reference: GitBoardReference) => boolean
}) {
  const local = reference.host === repository?.host && reference.repository.toLowerCase() === repository.repository.toLowerCase()
  const marker = reference.host === 'gitlab.com' && reference.kind === 'pull-request' ? '!' : '#'
  return <>{' '}<a className="hosted-activity-reference act-link" href={reference.url} target="_blank" rel="noopener noreferrer" title={reference.title}
    onClick={(event) => {
      if (!event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey && open?.(reference)) event.preventDefault()
    }}>{local ? '' : reference.repository}{marker}{reference.number}</a></>
}

function CommentDialog({ change, action, onClose, onSaved }: {
  change: ChangeComment
  action: CommentAction
  onClose: () => void
  onSaved: (item?: PullRequestActivityItem) => void
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const [text, setText] = useState(action.item.body ?? '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const title = action.deleting ? 'Delete comment' : 'Edit comment'

  useEffect(() => {
    const element = ref.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy || !action.item.version) return
    setBusy(true)
    setError('')
    try {
      onSaved(await change(action.item.id, action.item.version, action.deleting ? undefined : text))
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  return createPortal(<dialog ref={ref} className="fork-dialog diff-comment-dialog" aria-label={title}
    onCancel={(event) => { event.preventDefault(); if (!busy) onClose() }}>
    <form onSubmit={(event) => void submit(event)}>
      <h3>{title}</h3>
      {action.deleting ? <p className="hosted-activity-excerpt">{action.item.body}</p>
        : <label>Comment<textarea className="field" value={text} rows={7} disabled={busy}
          onChange={(event) => setText(event.target.value)} /></label>}
      {error && <p role="alert">{error}</p>}
      <div className="fork-dialog-actions">
        <button type="button" className="btn btn-ghost" disabled={busy} onClick={onClose}>Cancel</button>
        <button type="submit" className="btn btn-primary" disabled={busy || (!action.deleting && (!text.trim() || text === action.item.body))}>
          {action.deleting ? 'Delete' : 'Save'}
        </button>
      </div>
    </form>
  </dialog>, document.body)
}
