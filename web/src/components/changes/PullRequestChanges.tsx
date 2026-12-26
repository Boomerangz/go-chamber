import { useEffect, useRef, useState, type FormEvent } from 'react'
import { previewPullRequest, type PullRequestPreview } from '../../lib/api'
import { changesViewOf, keepPullRequestView } from '../../stores/changesView'
import { appendDraft } from '../../stores/drafts'
import { useLayoutStore } from '../../stores/layout'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { matches } from '../chat/useMedia'
import { focusIn } from '../shell/focus'
import { DiffView } from './DiffView'
import DiffCommentDialog, { type DiffCommentAnchor } from './DiffCommentDialog'
import NativeReviewDialog from './NativeReviewDialog'
import ChangesWalkthrough from './ChangesWalkthrough'
import PullRequestPublicationDialog from './PullRequestPublicationDialog'
import PullRequestActivity from './PullRequestActivity'

export default function PullRequestChanges({ sessionId, onBack }: { sessionId: string; onBack: () => void }) {
  const session = useSessionStore((s) => s.sessions.find((x) => x.id === sessionId))
  const wrap = useLayoutStore((s) => s.wrap)
  const [url, setURL] = useState(() => changesViewOf(sessionId).pullRequest?.url ?? '')
  const [preview, setPreview] = useState<PullRequestPreview | undefined>(() => changesViewOf(sessionId).pullRequest?.preview)
  const [expanded, setExpanded] = useState<string[]>(() => changesViewOf(sessionId).pullRequest?.expanded ?? [])
  const [walkthroughOpen, setWalkthroughOpen] = useState(() => !!changesViewOf(sessionId).pullRequest?.walkthroughOpen)
  const [activityOpen, setActivityOpen] = useState(() => !!changesViewOf(sessionId).pullRequest?.activityOpen)
  const [activityRevision, setActivityRevision] = useState(0)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(() => changesViewOf(sessionId).pullRequest?.previewError ?? '')
  const [reviewing, setReviewing] = useState(false)
  const [publishing, setPublishing] = useState(false)
  const [comment, setComment] = useState<DiffCommentAnchor>()
  const fileList = useRef<HTMLUListElement>(null)
  const request = useRef<AbortController>(null)
  useEffect(() => () => request.current?.abort(), [])

  const load = async (event: FormEvent) => {
    event.preventDefault()
    if (loading || !url.trim()) return
    const controller = new AbortController()
    request.current = controller
    setPreview(undefined)
    keepPullRequestView(sessionId, { preview: undefined, previewError: undefined })
    setLoading(true)
    setError('')
    try {
      const result = await previewPullRequest(sessionId, url.trim(), controller.signal)
      if (controller.signal.aborted) return
      setPreview(result)
      setExpanded([])
      keepPullRequestView(sessionId, { preview: result, expanded: [] })
    } catch (err) {
      if (!controller.signal.aborted) setError(describeError(err))
    } finally {
      if (!controller.signal.aborted) setLoading(false)
    }
  }

  const changeURL = (next: string) => {
    setURL(next)
    setPreview(undefined)
    setError('')
    setWalkthroughOpen(false)
    setActivityOpen(false)
    keepPullRequestView(sessionId, { url: next, preview: undefined, previewError: undefined, expanded: [], walkthroughOpen: false, activityOpen: false })
  }

  const toggleFile = (path: string) => {
    const next = expanded.includes(path) ? expanded.filter((name) => name !== path) : [...expanded, path]
    setExpanded(next)
    keepPullRequestView(sessionId, { expanded: next })
  }

  const openFile = (path: string) => {
    if (!expanded.includes(path)) toggleFile(path)
    const button = [...(fileList.current?.querySelectorAll<HTMLButtonElement>('.diff-file-toggle') ?? [])]
      .find((candidate) => candidate.title === path)
    button?.focus({ preventScroll: true })
    button?.scrollIntoView?.({ block: 'nearest' })
  }

  const toggleWalkthrough = () => {
    const next = !walkthroughOpen
    setWalkthroughOpen(next)
    keepPullRequestView(sessionId, { walkthroughOpen: next })
  }

  const toggleActivity = () => {
    const next = !activityOpen
    setActivityOpen(next)
    keepPullRequestView(sessionId, { activityOpen: next })
  }

  const commentSource = comment?.pullRequest ?? preview
  const activityURL = preview?.url ?? url.trim()

  return <section className="diff-panel hosted-diff" aria-label="Pull request changes">
    <header className="diff-head">
      <h2 className="section-title">Pull request</h2>
      <button type="button" className="btn btn-xs" onClick={onBack}>Local changes</button>
    </header>
    <form className="pull-request-form" onSubmit={(event) => void load(event)}>
      <label>Pull request URL
        <input type="url" className="field" value={url} disabled={loading} placeholder="https://github.com/owner/repo/pull/42"
          onChange={(event) => changeURL(event.target.value)} />
      </label>
      <button type="submit" className="btn btn-xs" disabled={loading || !url.trim()}>Load pull request</button>
      {!preview && <button type="button" className="btn btn-xs" disabled={!activityURL} aria-expanded={activityOpen} onClick={toggleActivity}>Activity</button>}
    </form>
    {loading && <p role="status">Loading Git host diff…</p>}
    {error && <p role="alert" className="diff-error">{error}</p>}
    {preview && (
      <div className="pull-request-heading">
        <h3>{preview.title || `${preview.repository} #${preview.number}`}</h3>
        <a href={preview.url} target="_blank" rel="noopener noreferrer" className="act-link">View on {preview.host === 'github.com' ? 'GitHub' : 'GitLab'}</a>
        <p>
          Base <code title={preview.base}>{preview.base.slice(0, 12)}</code>{' · '}
          Head <code title={preview.head}>{preview.head.slice(0, 12)}</code>
        </p>
        <div className="walkthrough-actions">
          {(preview.files.length > 0 || walkthroughOpen) && (
            <button type="button" className="btn btn-xs" aria-expanded={walkthroughOpen} onClick={toggleWalkthrough}>Walkthrough</button>
          )}
          {preview.files.length > 0 && <button type="button" className="btn btn-xs" onClick={() => setReviewing(true)}>Review</button>}
          <button type="button" className="btn btn-xs" onClick={() => setPublishing(true)}>Publish review</button>
          <button type="button" className="btn btn-xs" aria-expanded={activityOpen} onClick={toggleActivity}>Activity</button>
        </div>
      </div>
    )}
    {activityOpen && activityURL && <PullRequestActivity key={`${sessionId}:${activityURL}`} sessionId={sessionId} url={activityURL} revision={activityRevision} />}
    {preview && <>
      {walkthroughOpen && <ChangesWalkthrough sessionId={sessionId} scope="pull-request" files={preview.files}
        pullRequest={preview} reloadKey={preview.snapshot} onOpenFile={openFile} onComment={setComment} />}
      {preview.files.length === 0 && <p className="tray-empty">No changed files</p>}
      <ul className="diff-files" ref={fileList}>
        {preview.files.map((file) => {
          const open = expanded.includes(file.path)
          return <li key={file.path} className="diff-file">
            <div className="hosted-file-head">
              <button type="button" className="diff-file-toggle mono" aria-expanded={open} title={file.path}
                onClick={() => toggleFile(file.path)}>{file.path}</button>
              <button type="button" className="btn btn-ghost btn-xs" aria-label={`Comment on file ${file.path}`}
                onClick={() => setComment({ path: file.path })}>Comment</button>
            </div>
            {open && <DiffView diff={file.diff} path={file.path} wrap={wrap} onComment={(line) => setComment({ path: file.path, line })} />}
          </li>
        })}
      </ul>
      {reviewing && session && <NativeReviewDialog session={session} scope="" pullRequest={preview} onClose={() => setReviewing(false)} />}
      {publishing && <PullRequestPublicationDialog sessionId={sessionId} subject={preview} snapshot={preview.snapshot} onClose={() => {
        setPublishing(false)
        setActivityRevision((revision) => revision + 1)
      }} />}
      {comment && commentSource && <DiffCommentDialog anchor={{ ...comment, location: { branch: commentSource.headBranch, commit: commentSource.head } }}
        scope={`Pull request ${commentSource.url} · base ${commentSource.base}`} onClose={() => setComment(undefined)}
        onAdd={(text) => {
          appendDraft(sessionId, text)
          setComment(undefined)
          if (matches('(pointer: coarse)')) useSessionStore.getState().setPane('chat')
          else focusIn('.chat .composer :is(textarea, .composer-editor)', 'chat')
        }} />}
    </>}
  </section>
}
