import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import {
  ApiError, publishPullRequest, pullRequestPublicationStatus, replyToPullRequest,
  type PullRequestActivityItem, type PullRequestPublicationAction, type PullRequestPublicationReceipt, type PullRequestSubject,
} from '../../lib/api'
import { describeError } from '../../stores/notices'

interface FormState {
  revision: string
  action: PullRequestPublicationAction
  body: string
  key?: string
  receipt?: PullRequestPublicationReceipt
}

function readDraft(key: string, revision: string, initialBody: string): FormState {
  try {
    const raw = sessionStorage.getItem(key)
    if (raw) {
      const parsed: unknown = JSON.parse(raw)
      if (
        parsed &&
        typeof parsed === 'object' &&
        'revision' in parsed &&
        'action' in parsed &&
        'body' in parsed &&
        typeof parsed.revision === 'string' &&
        typeof parsed.body === 'string' &&
        (parsed.action === 'comment' || parsed.action === 'approve' || parsed.action === 'request-changes')
      ) {
        const previous = parsed as FormState
        if (previous.revision === revision) return previous
        return { revision, body: previous.body, action: previous.receipt?.status === 'partial' ? 'comment' : previous.action }
      }
    }
  } catch {
    // The dialog still works when browser storage is unavailable.
  }
  return { revision, action: 'comment', body: initialBody }
}

function publicationKey(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join('')
}

type Props = {
  sessionId: string
  onClose: () => void
} & ({ subject: PullRequestSubject; snapshot: string; linked?: boolean; initialBody?: string }
  | { replyTo: PullRequestActivityItem; url: string; onPublished: (item: PullRequestActivityItem) => void })

export default function PullRequestPublicationDialog(props: Props) {
  const { sessionId, onClose } = props
  const review = 'subject' in props ? props : undefined
  const thread = 'replyTo' in props ? props : undefined
  const title = thread ? 'Reply in thread' : 'Publish review'
  const dialog = useRef<HTMLDialogElement>(null)
  const storageKey = 'replyTo' in props ? `native-pr-reply:${sessionId}:${props.url}:${props.replyTo.id}`
    : `native-pr-publication:${sessionId}:${props.subject.url}`
  const [form, setForm] = useState(() => readDraft(storageKey, review?.snapshot ?? '', review?.initialBody ?? ''))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const receipt = form.receipt
  const waiting = Boolean(form.key && (!receipt || receipt.status === 'pending'))
  const canRetryComment = receipt?.status === 'partial' && receipt.canRetryComment
  const needsHostCheck = receipt?.status === 'unknown' || (receipt?.status === 'partial' && !canRetryComment)
  const closed = review?.subject.state !== 'open' && review?.subject.state !== 'opened'
  const finished = receipt?.status === 'published' || needsHostCheck
  const action = closed || canRetryComment ? 'comment' : form.action
  const validBody = new TextEncoder().encode(thread ? form.body : form.body.trim()).length <= 32 * 1024
  const canPublish = !finished && !waiting && validBody && (action === 'approve' || Boolean(form.body.trim()))

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const update = (next: FormState) => {
    setForm(next)
    try {
      sessionStorage.setItem(storageKey, JSON.stringify(next))
    } catch {
      // The current draft still lives in the dialog.
    }
  }

  const close = () => {
    if (busy) return
    if (receipt?.status === 'published') {
      try { sessionStorage.removeItem(storageKey) } catch { /* Browser storage is optional. */ }
    }
    onClose()
  }

  const prepareNew = () => {
    setError('')
    update({ ...form, action: receipt?.status === 'partial' ? 'comment' : action, key: undefined, receipt: undefined })
  }

  const publish = (key: string, body: string) => {
    if ('replyTo' in props) {
      return replyToPullRequest(sessionId, { key, body, url: props.url, comment: props.replyTo.id, discussion: props.replyTo.discussion })
    }
    return publishPullRequest(sessionId, { key, action, body, pullRequest: props.linked ? undefined : { url: props.subject.url, snapshot: props.snapshot } })
  }

  const send = async (event: FormEvent) => {
    event.preventDefault()
    if (busy || (!waiting && !canPublish)) return
    setBusy(true)
    setError('')
    const key = (waiting || receipt?.status === 'not-started') && form.key ? form.key : publicationKey()
    const pending = { ...form, action, key, receipt: undefined }
    update(pending)
    try {
      const result = waiting
        ? await pullRequestPublicationStatus(sessionId, key)
        : await publish(key, pending.body)
      const next = { ...pending, receipt: result }
      if (result.status === 'not-started') {
        setError('No publication was recorded. Try publishing again.')
      }
      update(next)
      if (thread && result.status === 'published' && result.activity) thread.onPublished(result.activity)
    } catch (err) {
      if (!waiting && err instanceof ApiError && err.status < 500) update({ ...pending, key: undefined })
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const publishedText = thread ? 'Reply published' : form.action === 'comment' ? 'Comment published' : 'Review published'
  return createPortal(
    <dialog ref={dialog} className="fork-dialog diff-comment-dialog" aria-label={title}
      onCancel={(event) => { event.preventDefault(); close() }}>
      <form onSubmit={(event) => void send(event)}>
        <h3>{title}</h3>
        {thread && <div>
          {thread.replyTo.author && <strong>{thread.replyTo.author}</strong>}
          {thread.replyTo.body && <p className="hosted-activity-excerpt">{thread.replyTo.body}</p>}
        </div>}
        {review && <>
        <p><a className="act-link" href={review.subject.url} target="_blank" rel="noopener noreferrer">{review.subject.repository} #{review.subject.number}</a>
          {' · '}<code title={review.subject.head}>{review.subject.head.slice(0, 12)}</code></p>
        <label>Verdict
          <select className="field" value={action} disabled={busy || waiting || finished || canRetryComment || closed}
            onChange={(event) => update({ ...form, action: event.target.value as PullRequestPublicationAction, key: undefined, receipt: undefined })}>
            <option value="comment">Comment</option>
            {!closed && <><option value="approve">Approve</option><option value="request-changes">Request changes</option></>}
          </select>
        </label>
        </>}
        <label>{thread ? 'Reply text' : 'Review text'}
          <textarea className="field" rows={7} value={form.body} disabled={busy || waiting || finished}
            onChange={(event) => update({ ...form, body: event.target.value, key: receipt?.status === 'not-started' ? undefined : form.key })} />
        </label>
        {!validBody && <p role="alert">{thread ? 'Reply' : 'Review'} text exceeds 32 KiB.</p>}
        {error && <p role="alert">{error}</p>}
        {receipt?.status === 'published' && <p role="status">{publishedText}. {receipt.url && <a className="act-link" href={receipt.url} target="_blank" rel="noopener noreferrer">View on host</a>}</p>}
        {receipt?.status === 'partial' && <p role="status">Verdict published. {receipt.message}</p>}
        {(receipt?.status === 'rejected' || receipt?.status === 'unknown') && <p role="alert">{receipt.message}</p>}
        {waiting && !busy && <p role="status">Waiting for publication confirmation.</p>}
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" disabled={busy} onClick={close}>{finished ? 'Close' : 'Cancel'}</button>
          {needsHostCheck && <button type="button" className="btn btn-xs" onClick={prepareNew}>Prepare new publication</button>}
          {!finished && <button type="submit" className="btn btn-primary" disabled={busy || (!waiting && !canPublish)}>
            {busy ? 'Working…' : waiting ? 'Check publication' : thread ? 'Send reply' : canRetryComment ? 'Publish comment only' : 'Publish'}
          </button>}
        </div>
      </form>
    </dialog>, document.body,
  )
}
