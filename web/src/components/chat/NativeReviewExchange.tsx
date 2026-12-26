import { restoreDialogFocus } from '../../lib/dialogFocus'
import WorkflowDetails from './WorkflowDetails'
import { useEffect, useRef, useState } from 'react'
import { nativeReviewLinks, stopNativeAutoReview, type NativeReviewLink } from '../../lib/api'
import { autoReviewLabels, autoReviewRunning } from '../../lib/autoReview'
import { changeScopeLabels } from '../../lib/walkthroughExport'
import { appendDraft } from '../../stores/drafts'
import { fail } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import PullRequestPublicationDialog from '../changes/PullRequestPublicationDialog'

function reviewScope(link: NativeReviewLink): string {
  if (link.pullRequest) return `${link.pullRequest.repository} #${link.pullRequest.number}`
  return link.scope === 'pull-request' ? 'Pull request' : changeScopeLabels[link.scope]
}

export default function NativeReviewExchange({ compact, sessionId, response, onRunningChange }: {
  compact: boolean
  sessionId: string
  response: string | undefined
  onRunningChange: (sessionId: string, running: boolean) => void
}) {
  const [links, setLinks] = useState<NativeReviewLink[]>([])
  const [selected, setSelected] = useState('')
  const [stopping, setStopping] = useState('')
  const publishButton = useRef<HTMLButtonElement>(null)
  const [publishing, setPublishing] = useState(false)
  const revision = useSessionStore((s) => s.workflowRevision)
  useEffect(() => {
    const controller = new AbortController()
    let timeout: ReturnType<typeof setTimeout> | undefined
    let running = false
    const load = async () => {
      try {
        const result = await nativeReviewLinks(sessionId, controller.signal)
        if (controller.signal.aborted) return
        setLinks(result)
        running = result.some((link) => autoReviewRunning(link.auto?.status))
        onRunningChange(sessionId, running)
      } catch {
        // A known run still needs its next status after a temporary disconnect.
      }
      if (running && !controller.signal.aborted) timeout = setTimeout(() => void load(), 700)
    }
    void load()
    return () => { controller.abort(); clearTimeout(timeout) }
  }, [sessionId, onRunningChange, revision])
  const link = links.find((candidate) => candidate.reviewId === selected) ?? links[0]
  if (!link) return null
  const isReview = link.reviewId === sessionId
  const target = isReview ? link.sourceId : link.reviewId
  const scope = reviewScope(link)
  const open = () => useSessionStore.getState().selectSession(target)
  const state = link.auto
  const running = autoReviewRunning(state?.status)
  const last = state?.rounds?.at(-1)

  const stop = async () => {
    setStopping(link.reviewId)
    try {
      await stopNativeAutoReview(sessionId, link.reviewId)
    } catch (err) {
      fail("Couldn't stop auto-review", err, sessionId)
      setStopping('')
    }
  }

  const transfer = () => {
    if (!response) return
    const subject = isReview ? `Review findings for ${scope}` : `Implementation response for ${scope}`
    appendDraft(target, `${subject}\n\n${response}`)
    void open()
  }
  return <div className="review-exchange" role="group" aria-label="Review sessions">
    <WorkflowDetails compact={compact} label={state ? autoReviewLabels[state.status] : 'Review sessions'}>
      {links.length > 1 && (
        <select className="field field-sm" aria-label="Linked review" value={link.reviewId}
          onChange={(event) => setSelected(event.target.value)}>
          {links.map((choice) => <option key={choice.reviewId} value={choice.reviewId}>
            {choice.reviewId === sessionId ? choice.sourceTitle || 'Implementation session' : choice.pullRequest ? reviewScope(choice) : choice.reviewTitle || reviewScope(choice)}
          </option>)}
        </select>
      )}
      <button type="button" className="btn btn-ghost btn-xs" title={isReview ? link.sourceTitle : link.reviewTitle}
        onClick={() => void open()}>{isReview ? 'Open implementation session' : 'Open review session'}</button>
      {link.pullRequest && <a className="act-link" href={link.pullRequest.url} target="_blank" rel="noopener noreferrer"
        title={`Head ${link.pullRequest.head}`}>{scope}</a>}
      {response && !running && <button type="button" className="btn btn-xs" onClick={transfer}>
        {isReview ? 'Add findings to implementation draft' : 'Add response to review draft'}
      </button>}
      {isReview && link.pullRequest && link.pullRequestSnapshot && <>
        <button ref={publishButton} type="button" className="btn btn-xs" onClick={() => setPublishing(true)}>Publish review</button>
        {publishing && <PullRequestPublicationDialog sessionId={sessionId} subject={link.pullRequest} snapshot={link.pullRequestSnapshot} linked
          initialBody={response} onClose={() => { setPublishing(false); restoreDialogFocus(publishButton.current) }} />}
      </>}
      {state && <span role="status" className="review-run-status">
        {autoReviewLabels[state.status]}
        {running && ` · Round ${(state.rounds?.length ?? 0) + (state.status === 'reviewing' ? 1 : 0)} of 5`}
      </span>}
      {running && <button type="button" className="btn btn-xs" disabled={stopping === link.reviewId} onClick={() => void stop()}>
        {stopping === link.reviewId ? 'Stopping auto-review…' : 'Stop auto-review'}
      </button>}
      {state?.error && <p className="review-run-status" role="alert">{state.error}</p>}
      {state?.status === 'disputed' && last && (
        <div className="review-dispute">
          <div><strong>Reviewer findings</strong><p>{last.findings}</p></div>
          <div><strong>Implementation response</strong><p>{last.response}</p></div>
        </div>
      )}
    </WorkflowDetails>
  </div>
}
