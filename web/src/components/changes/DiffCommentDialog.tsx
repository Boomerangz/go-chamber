import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import type { ChangeLocation, PullRequestSubject } from '../../lib/api'

export interface DiffCommentLine {
  number: number
  side: 'old' | 'new'
  excerpt: string
}

export interface DiffCommentAnchor {
  path: string
  line?: DiffCommentLine
  outdated?: boolean
  location?: ChangeLocation
  pullRequest?: PullRequestSubject
}

export default function DiffCommentDialog({ anchor, scope, onAdd, onClose }: {
  anchor: DiffCommentAnchor
  scope: string
  onAdd: (comment: string) => void
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [text, setText] = useState('')
  const location = anchor.location
  const path = anchor.path.replaceAll('\r', '\\r').replaceAll('\n', '\\n')
  const target = anchor.line ? `${path}:${anchor.line.number} (${anchor.line.side})` : `${path} (file)`
  const source = [
    scope,
    location?.branch && `branch ${location.branch}`,
    location?.commit && `commit ${location.commit}`,
    anchor.outdated && 'Outdated walkthrough excerpt',
  ].filter(Boolean).join(' · ')

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const comment = text.trim()
    if (!comment) return
    const reference = [`Diff comment · ${target}`, source, anchor.line && `> ${anchor.line.excerpt}`].filter(Boolean).join('\n')
    onAdd(`${reference}\n\n${comment}`)
  }

  return createPortal(
    <dialog ref={dialog} className="fork-dialog diff-comment-dialog" aria-label="Diff comment"
      onCancel={(event) => { event.preventDefault(); onClose() }}>
      <form onSubmit={submit}>
        <h3>Diff comment</h3>
        <p><code>{target}</code></p>
        <p>{source}</p>
        {anchor.line && <pre>{anchor.line.excerpt}</pre>}
        <label>Comment <textarea className="field" rows={4} value={text} onChange={(event) => setText(event.target.value)} /></label>
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" onClick={onClose}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={!text.trim()}>Add to draft</button>
        </div>
      </form>
    </dialog>, document.body,
  )
}
