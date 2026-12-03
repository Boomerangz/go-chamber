import { useEffect, useRef, useState } from 'react'
import { changesWalkthrough, type PullRequestSelection, type Walkthrough, type WalkthroughChoice, type WalkthroughHunk, type WalkthroughScope } from '../../lib/api'
import { downloadText } from '../../lib/download'
import { walkthroughHTML, walkthroughImportance, walkthroughMarkdown, walkthroughObservations } from '../../lib/walkthroughExport'
import { useLayoutStore } from '../../stores/layout'
import { describeError } from '../../stores/notices'
import { WalkthroughModel } from './WalkthroughModel'
import { DiffView } from './DiffView'
import type { DiffCommentAnchor } from './DiffCommentDialog'
import { MessageSquarePlus } from 'lucide-react'
import { icon } from '../icon'

const languages = {
  de: 'Deutsch', en: 'English', es: 'Español', fr: 'Français', it: 'Italiano', ja: '日本語', ko: '한국어',
  pl: 'Polski', 'pt-br': 'Português (Brasil)', ru: 'Русский', tr: 'Türkçe', uk: 'Українська',
  'zh-cn': '简体中文', 'zh-tw': '繁體中文',
}

interface Props {
  sessionId: string
  scope: WalkthroughScope
  files: { path: string }[]
  pullRequest?: PullRequestSelection
  reloadKey: string | null
  onOpenFile: (path: string) => void
  onComment?: (anchor: DiffCommentAnchor) => void
}

export default function ChangesWalkthrough({ sessionId, scope, files, pullRequest, reloadKey, onOpenFile, onComment }: Props) {
  const [state, setState] = useState<Walkthrough>({ status: 'idle' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [choice, setChoice] = useState<WalkthroughChoice>()
  const displayed = useRef<WalkthroughChoice>(undefined)
  const exportMenu = useRef<HTMLDetailsElement>(null)
  const defaultModel = useLayoutStore((s) => s.walkthroughModel)
  const wrap = useLayoutStore((s) => s.wrap)
  const selected = choice ?? { model: state.model ?? defaultModel, language: state.language ?? 'en' }
  const running = state.status === 'running'
  const listed = new Set(files.map(({ path }) => path))
  const anchored = state.steps?.some((step) => step.hunks?.length)
  const url = pullRequest?.url
  const snapshot = pullRequest?.snapshot

  useEffect(() => {
    if (reloadKey === null || busy) return
    let live = true
    let timer: ReturnType<typeof setTimeout> | undefined
    const sync = async (verify: boolean) => {
      try {
        const next = await changesWalkthrough(sessionId, 'GET', verify, scope, {
          choice, previous: displayed.current, pullRequest: url && snapshot ? { url, snapshot } : undefined,
        })
        if (!live) return
        if (next.steps?.length && next.model && next.language) {
          displayed.current = { model: next.model, language: next.language }
        }
        setState(next)
        if (next.status === 'running') timer = setTimeout(() => void sync(true), 1000)
        if (next.status === 'failed' && next.error) setError(next.error)
      } catch (err) {
        if (live) setError(describeError(err))
      }
    }
    void sync(true)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [sessionId, scope, choice, reloadKey, running, busy, url, snapshot])

  const select = (next: WalkthroughChoice) => {
    setError('')
    setChoice(next)
  }

  const act = async (method: 'POST' | 'DELETE') => {
    setBusy(true)
    setError('')
    try {
      const next = await changesWalkthrough(sessionId, method, false, scope, { choice: method === 'POST' ? selected : undefined, pullRequest })
      setState(next)
      if (method === 'POST' && next.model && next.language) {
        setChoice({ model: next.model, language: next.language })
      }
    } catch (err) {
      setError(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  const save = (format: 'md' | 'html') => {
    const name = `changes-walkthrough${scope ? `-${scope}` : ''}.${format}`
    setError('')
    try {
      if (format === 'md') downloadText(name, walkthroughMarkdown(state, scope), 'text/markdown;charset=utf-8')
      else downloadText(name, walkthroughHTML(state, scope), 'text/html;charset=utf-8')
      if (exportMenu.current) {
        exportMenu.current.open = false
        exportMenu.current.querySelector('summary')?.focus()
      }
    } catch (err) {
      setError(describeError(err))
    }
  }

  if (!files.length && state.status === 'idle') return null
  const file = (path: string) => listed.has(path)
    ? <button type="button" className="act-link" onClick={() => onOpenFile(path)}>{path}</button>
    : <code>{path}</code>
  const fileComment = (anchor: DiffCommentAnchor) => onComment && (
    <button type="button" className="btn btn-ghost btn-icon" aria-label={`Comment on file ${anchor.path}`} title="Comment on file"
      onClick={() => onComment(anchor)}><MessageSquarePlus {...icon(14)} /></button>
  )
  const fragments = (hunks: WalkthroughHunk[]) => (
    <ul className="walkthrough-fragments">
      {hunks.map((hunk, i) => {
        const hosted = (hunk.outdated ? undefined : state.currentPullRequest) ?? state.pullRequest
        const location = hosted ? { branch: hosted.headBranch, commit: hosted.head } : state.location
        const anchor = { path: hunk.path, outdated: hunk.outdated, location, pullRequest: hosted }
        return <li key={i}>
          <div className="walkthrough-fragment-path">
            {hunk.outdated ? <code>{hunk.path}</code> : file(hunk.path)}
            {fileComment(anchor)}
          </div>
          <DiffView diff={hunk.diff} path={hunk.path} wrap={wrap}
            onComment={onComment ? (line) => onComment({ ...anchor, line }) : undefined} />
        </li>
      })}
    </ul>
  )
  return (
    <section className="changes-walkthrough" aria-label="Changes walkthrough">
      <header>
        <h3>Changes walkthrough</h3>
        <div className="walkthrough-actions">
          {running ? (
            <button className="btn btn-xs" type="button" disabled={busy} onClick={() => void act('DELETE')}>Cancel</button>
          ) : (
            <button className="btn btn-xs" type="button" disabled={busy || files.length === 0} onClick={() => void act('POST')}>
              {state.steps?.length && !state.previousChoice ? 'Regenerate walkthrough' : 'Generate walkthrough'}
            </button>
          )}
          {!!state.steps?.length && (
            <details className="walkthrough-export" ref={exportMenu}>
              <summary className="btn btn-xs">Export</summary>
              <div className="walkthrough-export-formats">
                <button className="btn btn-xs" type="button" onClick={() => save('md')}>Export as Markdown</button>
                <button className="btn btn-xs" type="button" onClick={() => save('html')}>Export as HTML</button>
              </div>
            </details>
          )}
        </div>
      </header>
      <div className="walkthrough-options">
        <label>Model <WalkthroughModel label="Walkthrough model" value={selected.model} disabled={busy || running}
          onChange={(model) => select({ ...selected, model })} /></label>
        <label>Language <select className="field field-sm" aria-label="Walkthrough language" value={selected.language}
          disabled={busy || running} onChange={(event) => select({ ...selected, language: event.target.value })}>
          {Object.entries(languages).map(([code, label]) => <option key={code} value={code}>{label}</option>)}
        </select></label>
      </div>
      {running && <p role="status">Generating walkthrough…</p>}
      {error && <p role="alert">{error}</p>}
      {state.previousChoice && <p role="status">Showing the previous walkthrough</p>}
      {state.unverified ? <p role="status">The current diff is too large to verify this walkthrough.</p>
        : state.stale && !anchored && <p role="status">Outdated</p>}
      {state.steps && (
        <ol>
          {state.steps.map((step, i) => (
            <li key={i} className="walkthrough-step">
              <div className="walkthrough-step-heading">
                <h4>{step.title}</h4>
                {step.importance && step.importance !== 'normal' && <span className="walkthrough-importance">{walkthroughImportance[step.importance]}</span>}
                {step.outdated && <span className="walkthrough-outdated">Outdated</span>}
              </div>
              <p>{step.explanation}</p>
              {step.observation && (
                <p className="walkthrough-observation">
                  <strong>{walkthroughObservations[step.observation.kind]}</strong> · {step.observation.text}
                </p>
              )}
              {step.hunks?.length ? fragments(step.hunks)
                : <ul>{step.files.map((path) => <li key={path}>{file(path)} {fileComment({ path, outdated: state.stale, location: state.location })}</li>)}</ul>}
            </li>
          ))}
        </ol>
      )}
      {state.uncoveredHunks?.length ? (
        <details aria-label="Not covered"><summary>Not covered</summary>{fragments(state.uncoveredHunks)}</details>
      ) : Boolean(state.uncovered?.length) && (
        <details><summary>Files outside the walkthrough</summary>
          <ul>{state.uncovered?.map((path) => <li key={path}>{file(path)}</li>)}</ul>
        </details>
      )}
    </section>
  )
}
