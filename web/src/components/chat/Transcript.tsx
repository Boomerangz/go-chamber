import { Fragment, memo, useEffect, useId, useContext, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { motion } from 'motion/react'
import { ArrowUpRight, MoreHorizontal, FilePen, ListTree, Terminal, ThumbsDown, ThumbsUp, Webhook, Workflow, Wrench } from 'lucide-react'
import FeedbackDialog from '../feedback/FeedbackDialog'
import { useFeedbackStore } from '../../stores/feedback'
import { notify } from '../../stores/notices'
import { icon } from '../icon'
import Markdown from '../markdown/Markdown'
import CopyButton from '../markdown/CopyButton'
import { FileViewer, MdLink } from '../markdown/FileLink'
import GitReferenceCards from '../composer/GitReferenceCards'
import ShowAll from '../markdown/ShowAll'
import { useClip } from '../markdown/useClip'
import InlineDiff from './InlineDiff'
import ReasoningView from './ReasoningView'
import PathText from '../ui/PathText'
import { imageUrl, type Item, type TurnResult } from '../../lib/api'
import { diffStat, diffText, editDiff, formatStat, parseUnified, type DiffLine } from '../../lib/diff'
import { TURN_FAILED } from '../../lib/events'
import { SessionFolder } from '../../lib/files'
import { groupFailures, groupSummary } from '../../lib/group'
import { compactCost, compactCount, count, lineCount } from '../../lib/format'
import { splitGitReferences } from '../../lib/git-references'
import { inlineAttachmentNames, inlineImageSpans } from '../../lib/inline-attachments'
import { inlineTextFileSpans, previewInlineTextFile } from '../../lib/inline-text-files'
import { inlineOfficeFileSpans } from '../../lib/inline-office-files'
import { rowReveal } from '../../lib/motion'
import { relativePath } from '../../lib/path'
import { usePending } from '../../lib/pending'
import { toolInput, toolLabel, toolPath, toolSummary } from '../../lib/toolSummary'
import { sameNode, type ItemNode } from '../../lib/tree'
import { workspaceFileSpans } from '../../lib/workspace-files'
import { useSessionStore } from '../../stores/session'
import './Transcript.css'

type StopTask = (sessionId: string, taskId: string) => Promise<unknown> | void

export interface RowProps {
  node: ItemNode
  turn: number | undefined
  unseen: boolean
  reduced: boolean
  // animateIn only matters when the row mounts.
  animateIn: boolean
  onStopTask: StopTask
  // onRetry sends the failed turn's message again; given only to the error
  // that ends the transcript.
  onRetry?: () => Promise<unknown> | void
  // onEdit puts a message of the owner's into the composer to send again
  // ("Reuse"): ahead of nothing, or after the draft already there.
  onEdit?: (text: string) => void
  onAskAnother?: () => void
  onHandoff?: (item: Item) => void
  onSaveNote?: (item: Item) => Promise<void>
  // result is the turn result when this row ends a finished turn.
  result?: TurnResult
}

// LiveGrow smoothly interpolates the height of an item while it is actively
// streaming or pending so new lines glide open instead of snapping in steps.
// Once settled, inline height and clipping are cleared so hover controls and
// focus rings never clip and completed rows pay zero observer cost.
function LiveGrow({ active, reduced, children }: { active: boolean; reduced: boolean; children: ReactNode }) {
  const outerRef = useRef<HTMLDivElement>(null)
  const innerRef = useRef<HTMLDivElement>(null)
  const lock = active && !reduced

  useEffect(() => {
    const outer = outerRef.current
    const inner = innerRef.current
    if (!outer || !inner) return
    if (!lock) {
      if (!outer.style.height) {
        outer.classList.remove('is-live')
        return
      }
      const finalHeight = inner.offsetHeight
      if (finalHeight > 0) outer.style.height = `${finalHeight}px`
      const timer = setTimeout(() => {
        outer.style.height = ''
        outer.classList.remove('is-live')
      }, 210)
      return () => clearTimeout(timer)
    }
    const sync = () => {
      const h = inner.offsetHeight
      if (h > 0) outer.style.height = `${h}px`
    }
    outer.classList.add('is-live')
    sync()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(sync)
    ro.observe(inner)
    return () => ro.disconnect()
  }, [lock])

  return (
    <div ref={outerRef} className="live-grow">
      <div ref={innerRef} className="live-grow-inner">
        {children}
      </div>
    </div>
  )
}

// Row skips rendering unless its items changed: typing in the composer or
// streaming into the last item must not re-render a long transcript. The list
// has no AnimatePresence: its per-render key diffing is quadratic and its
// fresh context re-rendered every memoized row.
export const Row = memo(function Row({ node, turn, unseen, reduced, animateIn, onStopTask, onRetry, onEdit, result, onAskAnother, onHandoff, onSaveNote }: RowProps) {
  const reveal = rowReveal(reduced)
  const [entering, setEntering] = useState(() => animateIn && !reduced)
  const isLive = !node.group && live(node.item)
  const body = node.group ? (
    <GroupView nodes={node.group} onStopTask={onStopTask} />
  ) : (
    <ItemView node={node} onStopTask={onStopTask} onRetry={onRetry} onEdit={onEdit} onHandoff={onHandoff} onSaveNote={onSaveNote} />
  )
  return (
    <Fragment>
      {unseen && (
        <li className="unseen-mark" aria-label="New since your last visit">
          new since you left
        </li>
      )}
      <li
        className={`row row-${node.group ? 'tool_group' : node.item.kind}`}
        data-row={node.item.id}
      >
        {turn !== undefined && (
          <span className="turn-no" aria-label={`Turn ${turn}`}>
            {turn}.
          </span>
        )}
        <motion.div
          className={entering ? 'row-reveal is-entering' : 'row-reveal'}
          initial={animateIn ? reveal.initial : false}
          animate={reveal.animate}
          transition={reveal.transition}
          onAnimationComplete={() => {
            if (entering) setEntering(false)
          }}
        >
          <LiveGrow active={isLive && !entering} reduced={reduced}>
            {body}
          </LiveGrow>
        </motion.div>
      </li>
      {result && <TurnFoot result={result} />}
      {onAskAnother && result?.text?.trim() && !result.isError && !result.stopped && !result.interruptionReason &&
        <li className="turn-foot"><button type="button" className="btn btn-xs" onClick={onAskAnother}>Ask another model</button></li>}
    </Fragment>
  )
}, (a, b) => a.turn === b.turn && a.unseen === b.unseen && a.reduced === b.reduced &&
  a.onStopTask === b.onStopTask && a.onRetry === b.onRetry && a.onEdit === b.onEdit && a.result === b.result && a.onAskAnother === b.onAskAnother &&
  a.onHandoff === b.onHandoff && a.onSaveNote === b.onSaveNote && sameNode(a.node, b.node))

const live = (item: Item) => item.status === 'streaming' || item.status === 'pending'

// StopTag marks a line its turn left unfinished: the owner stopped the turn.
const StopTag = ({ item }: { item: Item }) => (item.status === 'stopped' ? <span className="exit-tag stop-tag">stopped</span> : null)

// Tools whose input is an edit to a file, drawn as a diff.
const EDIT_TOOLS = new Set(['Edit', 'MultiEdit', 'Write', 'NotebookEdit'])

interface ItemViewProps {
  node: ItemNode
  onStopTask: StopTask
  onRetry?: () => Promise<unknown> | void
  onEdit?: (text: string) => void
  onHandoff?: (item: Item) => void
  onSaveNote?: RowProps['onSaveNote']
}

function ItemView({ node, onStopTask, onRetry, onEdit, onHandoff, onSaveNote }: ItemViewProps) {
  const item = node.item
  const failed = item.status === 'failed'
  switch (item.kind) {
    case 'user_message':
      return <UserMessage item={item} onEdit={onEdit} onSaveNote={onSaveNote} />
    case 'assistant_message':
      return <AssistantMessage item={item} onHandoff={onHandoff} onSaveNote={onSaveNote} />
    case 'reasoning':
      return <ReasoningView text={item.text ?? ''} streaming={live(item)} />
    case 'plan':
      return (
        <div className="item plan">
          <Markdown text={item.text ?? ''} />
          <HandoffAction item={item} onHandoff={onHandoff} />
        </div>
      )
    case 'error':
      return <ErrorView item={item} onRetry={onRetry} />
    case 'command': {
      const head = (
        <>
          <ItemIcon label="command" item={item}>
            <Terminal {...icon(13)} />
          </ItemIcon>
          <span className="item-line">
            <code className="line-cut" title={commandText(item)}>
              {commandText(item)}
            </code>
            {item.exitCode !== undefined ? (
              // a clean exit says nothing: only a failing code is tagged
              item.exitCode !== 0 && <span className="exit-tag exit-bad">exit {item.exitCode}</span>
            ) : item.status === 'stopped' ? (
              <StopTag item={item} />
            ) : (
              // Finished without an exit code: refused before it ran.
              item.status === 'completed' && <span className="exit-tag">not run</span>
            )}
          </span>
        </>
      )
      return (
        <div className={`item command state-${item.status}`}>
          {item.text ? <Folded label="Output" head={head} text={item.text} open={failed} streaming={live(item)} /> : head}
        </div>
      )
    }
    case 'file_change': {
      const lines = item.diff ? parseUnified(item.diff) : editDiff(item.input)
      return (
        <div className={`item file state-${item.status}`}>
          <ItemIcon label="file change" item={item}>
            <FilePen {...icon(13)} />
          </ItemIcon>
          {item.path ? (
            <code className="line-cut path-line" title={item.path}>
              <FilePath path={item.path} />
            </code>
          ) : (
            <code className="line-cut" title={item.name}>
              {item.name}
            </code>
          )}
          {lines && lines.length > 0 ? (
            <DiffFold lines={lines} raw={item.diff} open={failed} />
          ) : (
            <InputFold input={item.input} />
          )}
        </div>
      )
    }
    case 'hook':
      return <HookView item={item} />
    case 'decision':
      return <DecisionView item={item} />
    case 'context':
      return <ContextView item={item} />
    case 'subagent':
      return <SubagentView node={node} onStopTask={onStopTask} />
    default: {
      const summary = toolSummary(item)
      const path = toolPath(item)
      const edit = item.name && EDIT_TOOLS.has(item.name) ? editDiff(item.input) : null
      const diffed = !!edit && edit.length > 0
      const head = (
        <>
          <ItemIcon label="tool" item={item}>
            <Wrench {...icon(13)} />
          </ItemIcon>
          <span className="item-line">
            <code title={item.name}>{toolLabel(item.name)}</code>
            {summary && (
              <span className="item-summary" title={summary}>
                {path ? <FilePath path={path} /> : summary}
              </span>
            )}
            <StopTag item={item} />
          </span>
        </>
      )
      // A question left unanswered (its turn was cut off) keeps its words in
      // view; its raw input says nothing more.
      const asked = item.name && QUESTIONS.has(item.name) ? questionsOf(item.input) : []
      // The diff shows what an edit's input says; other input folds behind
      // the line itself rather than a row of its own.
      const input = diffed || asked.length > 0 ? undefined : toolInput(item.input)
      const output = item.text ? <Folded label="Output" text={item.text} open={failed} streaming={live(item)} preview /> : null
      return (
        <div className={`item tool state-${item.status}`}>
          {input ? (
            // the line opens its input, and the output under it: one row folded
            <details className="tool-line" open={(failed && !!item.text) || undefined}>
              <summary title="Show input">{head}</summary>
              <div className="item-output-body">
                <pre>{input}</pre>
                <CopyButton text={input} className="item-output-copy" />
              </div>
              {output}
            </details>
          ) : diffed || !item.text ? (
            head
          ) : (
            <Folded label="Output" head={head} text={item.text} open={failed} streaming={live(item)} />
          )}
          {asked.map((q, i) => (
            <p key={i} className="question-asked">
              {q}
            </p>
          ))}
          {diffed && <DiffFold lines={edit} />}
          {diffed && output}
        </div>
      )
    }
  }
}

// FilePath writes a path the agent worked on from the session folder, its
// start giving way so the file name stays; the full path is on hover.
function FilePath({ path }: { path: string }) {
  const folder = useContext(SessionFolder)
  return <PathText path={relativePath(path, folder)} title={path} />
}

// questionsOf reads the question texts an AskUserQuestion input carries.
function questionsOf(input: unknown): string[] {
  const list = input && typeof input === 'object' ? (input as { questions?: unknown }).questions : undefined
  if (!Array.isArray(list)) return []
  return list.map((q) => inputString(q, 'question')).filter((q): q is string => !!q)
}

function InputFold({ input }: { input: unknown }) {
  const text = toolInput(input)
  return text ? <Folded label="Input" text={text} /> : null
}

// DiffFold folds a diff behind its +/− count; the copy is the diff as text.
function DiffFold({ lines, raw, open = false }: { lines: DiffLine[]; raw?: string; open?: boolean }) {
  const isDiff = lines.some((line) => line.kind !== 'ctx')
  return (
    <Folded label="Diff" text={raw ?? diffText(lines)} stat={isDiff ? formatStat(diffStat(lines)) : undefined} open={open}>
      <InlineDiff lines={lines} />
    </Folded>
  )
}

// ItemIcon pairs a drawn icon with words for a screen reader: what the line
// is and, when it is not simply done, its state.
function ItemIcon({ label, item, children }: { label: string; item: Item; children: ReactNode }) {
  const state = item.status === 'failed' || item.status === 'stopped' ? item.status : live(item) ? 'running' : ''
  const words = [label, state].filter(Boolean).join(', ')
  return (
    <span className="item-icon">
      {children}
      {words && <span className="sr-only">{words}</span>}
    </span>
  )
}

// useTapActions shows a message's actions after a tap on the message: a
// touch screen has no hover, and a row of buttons under every message would
// double the transcript. A tap on a link, a button or a selection of text
// leaves them as they are; the stylesheet uses the class only on touch.
function useTapActions(): [boolean, (e: React.MouseEvent) => void] {
  const [shown, setShown] = useState(false)
  const onClick = (e: React.MouseEvent) => {
    if ((e.target as Element).closest('a, button, summary, input, textarea, select')) return
    if (window.getSelection()?.toString()) return
    setShown((v) => !v)
  }
  return [shown, onClick]
}

// A user message this long folds behind "show more": a pasted log should not
// push the answer off screen.
const LONG_LINES = 20
const LONG_CHARS = 2000

// UserMessage is a turn's opening words, which can be copied or taken back
// into the composer to send again.
function UserMessage({ item, onEdit, onSaveNote }: { item: Item; onEdit?: (text: string) => void; onSaveNote?: RowProps['onSaveNote'] }) {
  const { text, references } = splitGitReferences(item.text ?? '')
  const markedFiles = text.includes('@"') ? workspaceFileSpans(text) : []
  const markedImages = item.images?.length && text.includes('@image(') ? inlineImageSpans(text) : []
  const markedLocal = text.includes('@text(') ? inlineTextFileSpans(text) : []
  const markedOffice = text.includes('@office(') ? inlineOfficeFileSpans(text) : []
  const native = useSessionStore((state) => !!(markedFiles.length || markedImages.length || markedLocal.length || markedOffice.length) && state.sessions.some((session) => session.id === item.sessionId && session.agent === 'native'))
  const inline = native ? [
    ...markedFiles.map((file) => ({ ...file, kind: 'workspace' as const })),
    ...markedLocal.map((file) => ({ ...file, kind: 'local' as const })),
    ...markedOffice.map((file) => ({ ...file, kind: 'office' as const })),
    ...markedImages.filter((image) => item.images?.includes(image.id)).map((image) => ({ ...image, kind: 'image' as const })),
  ].sort((a, b) => a.from - b.from) : []
  const gallery = item.images?.filter((id) => !inline.some((marker) => marker.kind === 'image' && marker.id === id))
  const visibleText = native && (markedLocal.length || markedOffice.length) ? inlineAttachmentNames(text) : text
  const long = visibleText.split('\n').length > LONG_LINES || visibleText.length > LONG_CHARS
  const [expanded, setExpanded] = useState(false)
  const [previewLocal, setPreviewLocal] = useState<{ name: string; text?: string; officeId?: string }>()
  const [actions, tap] = useTapActions()
  return (
    <div className={`item user${long && !expanded ? ' folded' : ''}${actions ? ' actions-shown' : ''}`} onClick={tap}>
      <OriginTag item={item} />
      <div className="user-text">{inline.map((marker, i) => <Fragment key={marker.from}>
        {text.slice(inline[i - 1]?.to ?? 0, marker.from)}
        {marker.kind === 'workspace' ? <MdLink href={encodeURIComponent(marker.path)}>{marker.path}</MdLink> : marker.kind === 'local'
          ? <button type="button" className="act-link" onClick={() => {
            const snapshot = previewInlineTextFile(marker.encoded)
            if (snapshot !== undefined) setPreviewLocal({ name: marker.name, text: snapshot })
          }}>{marker.name}</button> : marker.kind === 'office' ? <button type="button" className="act-link"
            onClick={() => setPreviewLocal({ name: marker.name, officeId: marker.id })}>{marker.name}</button> :
          <a href={imageUrl(item.sessionId, marker.id)} target="_blank" rel="noopener noreferrer">{marker.name}</a>}
      </Fragment>)}{text.slice(inline.at(-1)?.to ?? 0)}</div>
      {previewLocal && <FileViewer sessionId={item.sessionId} path={previewLocal.name} snapshot={previewLocal.text}
        officeId={previewLocal.officeId} onClose={() => setPreviewLocal(undefined)} />}
      {references.length > 0 && <div className="git-reference-cards" role="group" aria-label="Git references">
        <GitReferenceCards items={references} />
      </div>}
      {long && (
        <button type="button" className="act-link" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          {expanded ? 'show less' : 'show more'}
        </button>
      )}
      {gallery?.length ? (
        <div className="item-images">
          {gallery.map((id) => (
            <a key={id} href={imageUrl(item.sessionId, id)} target="_blank" rel="noopener noreferrer">
              <img src={imageUrl(item.sessionId, id)} alt="attached image" loading="lazy" />
            </a>
          ))}
        </div>
      ) : null}
      {text.trim() && (
        <div className="msg-actions">
          <CopyButton text={visibleText} label="Copy" className="msg-action" />
          {onSaveNote && <SaveNoteAction item={item} onSaveNote={onSaveNote} className="msg-action" />}
          {onEdit && (
            <button
              type="button"
              className="btn btn-ghost btn-xs msg-action"
              title="Put this message in the composer"
              onClick={() => onEdit(item.text ?? '')}
            >
              Reuse
            </button>
          )}
        </div>
      )}
    </div>
  )
}

// AssistantMessage ends in a caret while it streams; once done, the raw
// markdown can be copied whole.
function AssistantMessage({ item, onHandoff, onSaveNote }: { item: Item; onHandoff?: (item: Item) => void; onSaveNote?: RowProps['onSaveNote'] }) {
  const streaming = live(item)
  const text = item.text ?? ''
  const [actions, tap] = useTapActions()
  const [fbDialog, setFbDialog] = useState<'up' | 'down' | null>(null)
  const feedback = useFeedbackStore((s) => s.bySession[item.sessionId]?.messages[item.id])
  const removeMessageFeedback = useFeedbackStore((s) => s.removeMessage)
  const actionsId = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const popover = useRef<HTMLDivElement>(null)
  const available = !item.parentItemId && (onHandoff || onSaveNote)
  const canRate = !streaming && item.status === 'completed' && !item.parentItemId && !!text.trim()
  return (
    <div className={`item assistant${available ? ' has-reply-actions' : ''}${streaming ? ' streaming' : ''}${actions ? ' actions-shown' : ''}`} onClick={tap}>
      <Markdown text={text} />
      {!streaming && text.trim() && <CopyButton text={text} label="Copy reply" iconOnly className="msg-copy" />}
      {canRate && (
        <span className="msg-feedback">
          <button
            type="button"
            className="btn btn-ghost btn-icon"
            aria-label="Like answer"
            aria-pressed={feedback?.rating === 'up'}
            title={feedback?.rating === 'up' && feedback.note ? feedback.note : 'Like answer'}
            onClick={() => {
              if (feedback?.rating === 'up') {
                void removeMessageFeedback(item.sessionId, item.id).catch((err: unknown) =>
                  notify({ kind: 'error', text: err instanceof Error ? err.message : 'Failed to remove feedback' }),
                )
              } else {
                setFbDialog('up')
              }
            }}
          >
            <ThumbsUp {...icon(14)} />
          </button>
          <button
            type="button"
            className="btn btn-ghost btn-icon"
            aria-label="Dislike answer"
            aria-pressed={feedback?.rating === 'down'}
            title={feedback?.rating === 'down' && feedback.note ? feedback.note : 'Dislike answer'}
            onClick={() => {
              if (feedback?.rating === 'down') {
                void removeMessageFeedback(item.sessionId, item.id).catch((err: unknown) =>
                  notify({ kind: 'error', text: err instanceof Error ? err.message : 'Failed to remove feedback' }),
                )
              } else {
                setFbDialog('down')
              }
            }}
          >
            <ThumbsDown {...icon(14)} />
          </button>
        </span>
      )}
      {fbDialog && (
        <FeedbackDialog
          sessionId={item.sessionId}
          itemId={item.id}
          initialRating={fbDialog}
          initialNote={feedback?.note ?? ''}
          onClose={() => setFbDialog(null)}
        />
      )}
      {available && item.status === 'completed' && text.trim() && <>
        <button ref={trigger} type="button" className="btn btn-ghost btn-icon reply-more" popoverTarget={actionsId}
          aria-label="Reply actions" title="Reply actions"><MoreHorizontal {...icon(16)} /></button>
        <div id={actionsId} ref={popover} popover="auto" className="reply-actions" role="group" aria-label="Reply actions"
          onClickCapture={() => {
            popover.current?.hidePopover()
            trigger.current?.focus({ preventScroll: true })
          }}>
          <HandoffAction item={item} onHandoff={onHandoff} />
          {onSaveNote && <SaveNoteAction item={item} onSaveNote={onSaveNote} className="msg-action" />}
        </div>
      </>}
    </div>
  )
}

function SaveNoteAction({ item, onSaveNote, className }: {
  item: Item; onSaveNote: NonNullable<RowProps['onSaveNote']>; className: string
}) {
  const [save, pending] = usePending(onSaveNote)
  if (item.status !== 'completed' || item.parentItemId || !item.text?.trim()) return null
  return <button type="button" className={`btn btn-ghost btn-xs ${className}`} disabled={pending}
    onClick={() => void save(item)}>Save as note</button>
}

function HandoffAction({ item, onHandoff }: { item: Item; onHandoff?: (item: Item) => void }) {
  if (!onHandoff || item.status !== 'completed' || item.parentItemId || !item.text?.trim()) return null
  const plan = item.kind === 'plan'
  return <button type="button" className="btn btn-ghost btn-xs msg-handoff"
    aria-label={plan ? 'Start new session from this plan' : 'Start new session from this answer'}
    onClick={() => onHandoff(item)}>
    <ArrowUpRight {...icon(14)} />
    {plan ? 'Start from plan' : 'Start from answer'}
  </button>
}

// ErrorView shows what broke, in the open: an error folded away reads as a
// normal finish. The error that ends the transcript offers to try again.
function ErrorView({ item, onRetry }: { item: Item; onRetry?: () => Promise<unknown> | void }) {
  const [retry, retrying] = usePending(async () => onRetry?.())
  return (
    <div className="item item-error">
      <span className="error-kw">{item.name === TURN_FAILED ? 'turn failed' : 'error'}</span>
      <span className="error-text">{item.text?.trim() || 'Something went wrong.'}</span>
      {onRetry && (
        <button type="button" className="act-link error-retry" aria-busy={retrying} onClick={() => void retry()}>
          {retrying ? 'Retrying…' : 'Retry'}
        </button>
      )}
    </div>
  )
}

// A request without a name of its own; its record says what was decided.
const GENERIC_REQUESTS = new Set(['', 'Question', 'Request', 'AskUserQuestion'])
// Questions: declining one skips it, which is no refusal of anything.
const QUESTIONS = new Set(['Question', 'AskUserQuestion'])

// DecisionView is the one-line record an answered request leaves: the
// outcome keyword and the request's name, its detail beneath. Only a denied
// request is struck through (an approved one struck would read as
// cancelled). A question has no name worth naming; its record is the
// answer, read plainly.
function DecisionView({ item }: { item: Item }) {
  const name = item.name?.trim() ?? ''
  const skipped = item.decision === 'denied' && QUESTIONS.has(name)
  const decision = skipped ? 'skipped' : (item.decision ?? 'answered')
  const named = !GENERIC_REQUESTS.has(name)
  const answer = !named && decision === 'answered'
  return (
    <div className={`item decision decision-${decision}${answer ? ' decision-answer' : ''}`}>
      <span className="decision-kw">{decision}</span>
      {!answer && !skipped && (
        <span className={`decision-name${decision === 'denied' ? ' struck' : ''}`}>{item.name || 'Request'}</span>
      )}
      <OriginTag item={item} />
      {item.text && <span className="decision-text">{item.text}</span>}
    </div>
  )
}

function ContextView({ item }: { item: Item }) {
  const sources = Array.isArray(item.input)
    ? (item.input as Array<{ sessionId?: string; label?: string; capturedThroughSeq?: number; truncated?: boolean }>)
    : []
  if (sources.length === 0) return null
  return (
    <details className="item-context">
      <summary>
        Context from {sources.length} {sources.length === 1 ? 'session' : 'sessions'}
      </summary>
      <ul className="item-context-list">
        {sources.map((src, i) => (
          <li key={src.sessionId ?? i}>
            {src.sessionId ? (
              <button
                type="button"
                className="file-link session-ref-chip"
                onClick={() => void useSessionStore.getState().selectSession(src.sessionId!)}
              >
                {src.label || src.sessionId}
              </button>
            ) : (
              <span>{src.label || 'Unknown session'}</span>
            )}
            {src.truncated ? ' (truncated)' : ''}
          </li>
        ))}
      </ul>
    </details>
  )
}

// OriginTag marks what another agent wrote or decided in the owner's place.
function OriginTag({ item }: { item: Item }) {
  if (item.origin === 'mcp') return <span className="origin-tag">via MCP</span>
  if (item.origin === 'scheduled') return <span className="origin-tag">Scheduled</span>
  if (item.origin === 'session-message') {
    return (
      <span className="origin-tag">
        from session{' '}
        {item.senderId && (
          <button
            type="button"
            className="file-link session-ref-chip"
            onClick={() => void useSessionStore.getState().selectSession(item.senderId!)}
          >
            @{item.senderId}
          </button>
        )}
      </span>
    )
  }
  return item.origin === 'auto-review' ? <span className="origin-tag">Auto-review</span> : null
}

// stepLine says in one line what a subagent's step was.
function stepLine(item: Item, folder: string | undefined): string {
  switch (item.kind) {
    case 'assistant_message':
    case 'plan':
    case 'reasoning':
    case 'error':
      return item.text?.trim().split('\n')[0]?.trim() || item.kind
    case 'command':
      return commandText(item)
    case 'file_change':
      return `edit ${item.path ? relativePath(item.path, folder) : item.name || ''}`.trim()
    default: {
      const summary = toolSummary(item)
      return summary ? `${toolLabel(item.name)} ${summary}` : toolLabel(item.name)
    }
  }
}

function SubagentView({ node, onStopTask }: { node: ItemNode; onStopTask: StopTask }) {
  const item = node.item
  const type = inputString(item.input, 'subagent_type')
  const summary = toolSummary(item)
  // A subagent without a type or a tool name (Codex's "agent") is named by
  // what it was asked.
  const named = item.name && item.name !== 'agent' ? item.name : undefined
  const name = type || named || summary || 'agent'
  const about = summary !== name ? summary : undefined
  const finished = item.status === 'completed' || item.status === 'failed' || item.status === 'stopped'
  // Stopping removes the button when the task ends, so it stays busy after
  // the request went through.
  const [stop, stopping] = usePending(async () => onStopTask(item.sessionId, item.agentId!), { holdOnSuccess: true })
  const steps = node.children.length > 0 && (
    <ol className="subagent-items">
      {node.children.map((child) => (
        <li key={child.item.id}>
          <ItemView node={child} onStopTask={onStopTask} />
        </li>
      ))}
    </ol>
  )
  const folder = useContext(SessionFolder)
  const last = node.children.length > 0 ? stepLine(node.children[node.children.length - 1]!.item, folder) : ''
  return (
    <div className={`item subagent state-${item.status}`}>
      <div className="subagent-head">
        <ItemIcon label="" item={item}>
          <Workflow {...icon(13)} />
        </ItemIcon>
        <span className="subagent-name" title={type || named ? undefined : name}>
          subagent: {name}
        </span>
        {about && (
          <span className="item-summary" title={about}>
            {about}
          </span>
        )}
        <StopTag item={item} />
        {item.agentId && !finished && (
          <button
            type="button"
            className="btn btn-danger btn-xs stop-task"
            aria-busy={stopping}
            onClick={() => void stop()}
          >
            {stopping ? 'Stopping…' : 'Stop'}
          </button>
        )}
      </div>
      {item.text && <Folded label="Output" text={item.text} open={item.status === 'failed'} />}
      {/* A finished subagent folds its steps away; a running one shows them. */}
      {steps && finished ? (
        <details className="item-output subagent-steps">
          <summary>
            <span className="item-output-label">
              {node.children.length} {node.children.length === 1 ? 'step' : 'steps'}
            </span>
            <span className="item-output-preview" title={last}>
              last: {last}
            </span>
          </summary>
          {steps}
        </details>
      ) : (
        steps
      )}
    </div>
  )
}

// GroupView is a run of finished tool lines folded into one line saying what
// they did; opened, it lists them as they were.
function GroupView({ nodes, onStopTask }: { nodes: ItemNode[]; onStopTask: StopTask }) {
  const [open, setOpen] = useState(false)
  const summary = groupSummary(nodes)
  const calls = nodes.filter((n) => n.item.kind !== 'reasoning').length
  const failures = groupFailures(nodes)
  return (
    <details className="item tool-group" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>
        <span className="item-icon">
          <ListTree {...icon(13)} />
          <span className="sr-only">{calls} tool calls</span>
        </span>
        <span className="tool-group-label" title={summary}>
          {summary}
        </span>
        {failures > 0 && <span className="exit-tag exit-bad">{failures} failed</span>}
      </summary>
      {open && (
        <ol className="tool-group-items">
          {nodes.map((member) => (
            <li key={member.item.id}>
              <ItemView node={member} onStopTask={onStopTask} />
            </li>
          ))}
        </ol>
      )}
    </details>
  )
}

// cutOff says why a turn ended before it was done, after its keyword.
const cutOff: Record<string, string> = {
  crashed: 'the agent exited',
  server_restart: 'DSX restarted',
  quota: 'the subscription limit was reached',
}

// TurnFoot closes a finished turn with what its result says it cost, and
// records a turn the owner stopped or one that was cut off (in ink: the
// banner that said so goes once the next turn starts, this stays).
function TurnFoot({ result }: { result: TurnResult }) {
  const parts: string[] = []
  const exact: string[] = []
  if (result.inputTokens) {
    parts.push(`${compactCount(result.inputTokens)} in`)
    exact.push(`${count(result.inputTokens)} in`)
  }
  if (result.outputTokens) {
    parts.push(`${compactCount(result.outputTokens)} out`)
    exact.push(`${count(result.outputTokens)} out`)
  }
  if (result.costUsd) {
    parts.push(compactCost(result.costUsd))
    exact.push(`$${result.costUsd.toFixed(4)}`)
  }
  const interrupted = !result.stopped && !!result.interruptionReason
  const keyword = result.stopped ? 'turn stopped' : interrupted ? 'turn interrupted' : ''
  if (interrupted && cutOff[result.interruptionReason!]) parts.unshift(cutOff[result.interruptionReason!]!)
  if (parts.length === 0 && !keyword) return null
  const exactTitle = exact.length > 0 && exact.join(' · ') !== parts.join(' · ') ? exact.join(' · ') : undefined
  return (
    <li className="turn-foot" aria-label={result.stopped ? 'Turn stopped' : interrupted ? 'Turn interrupted' : 'Turn usage'} title={exactTitle}>
      {keyword && <span className="stop-kw">{keyword}</span>}
      {keyword && parts.length > 0 && ' · '}
      {parts.join(' · ')}
    </li>
  )
}

// Folded keeps tool output out of the way: long command output and diffs
// used to fill the whole chat. The summary says how much is inside (or, with
// stat, the +/− count of a diff) and, with preview, its last line. Failed
// output opens by itself; streaming output stays scrolled to its end unless
// the reader scrolled up. children replace the plain text body.
const Folded = memo(function Folded({
  label,
  text,
  open = false,
  streaming = false,
  preview = false,
  stat,
  head,
  children,
}: {
  label: string
  text: string
  open?: boolean
  streaming?: boolean
  preview?: boolean
  stat?: string
  // head, when given, is the item's own line: it opens the fold, so the
  // output takes no row of its own until asked for
  head?: ReactNode
  children?: ReactNode
}) {
  const lines = text.replace(/\n$/, '').split('\n')
  const last = preview ? lines.findLast((line) => line.trim())?.trim() : undefined
  const [shown, setShown] = useState(open)
  const [pre, clip] = useClip<HTMLPreElement>([text, shown])
  const stick = useRef(true)
  const toEnd = () => {
    const el = pre.current
    if (el && stick.current) el.scrollTop = el.scrollHeight
  }
  useLayoutEffect(() => {
    if (streaming) toEnd()
    // eslint-disable-next-line react-hooks/exhaustive-deps -- toEnd reads refs only
  }, [text, streaming])
  return (
    <details
      className={head ? 'item-output headed' : 'item-output'}
      open={open || undefined}
      onToggle={(e) => {
        setShown(e.currentTarget.open)
        if (streaming && e.currentTarget.open) toEnd()
      }}
    >
      {head ? (
        <summary title={`${label} · ${lineCount(lines.length)}`}>{head}</summary>
      ) : (
        <summary>
          <span className="item-output-label">
            {label} ·{' '}
            {stat ? <span className="diff-stat">{stat}</span> : lineCount(lines.length)}
          </span>
          {last && (
            <span className="item-output-preview" title={last}>
              {last}
            </span>
          )}
        </summary>
      )}
      <div className="item-output-body">
        {children ?? (
          <pre
            ref={pre}
            className={clip.full ? 'full' : undefined}
            onScroll={(e) => {
              const el = e.currentTarget
              stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 8
            }}
          >
            {text}
          </pre>
        )}
        <CopyButton text={text} className="item-output-copy" />
      </div>
      {!children && <ShowAll clip={clip} lines={lines.length} />}
    </details>
  )
})

const hookBadge: Record<string, string> = { success: 'ok', blocked: 'blocked', error: 'error' }

// HookView shows a user-configured hook the agent ran; a hook that blocked
// the agent explains why the agent continued.
function HookView({ item }: { item: Item }) {
  const outcome = item.outcome ?? (live(item) ? 'running' : 'success')
  const head = (
    <>
      <span className="item-icon">
        <Webhook {...icon(13)} />
      </span>
      <span className="hook-name">{item.name} hook</span>
      <span className={`hook-badge hook-${outcome}`}>{hookBadge[outcome] ?? outcome}</span>
      {item.text && (
        <span className="hook-preview" title={item.text}>
          {item.text}
        </span>
      )}
    </>
  )
  if (!item.text) return <div className={`item hook outcome-${outcome}`}>{head}</div>
  return (
    <details className={`item hook outcome-${outcome}`}>
      <summary>{head}</summary>
      <pre>{item.text}</pre>
    </details>
  )
}

function inputString(input: unknown, key: string): string | undefined {
  if (!input || typeof input !== 'object') return undefined
  const value = (input as Record<string, unknown>)[key]
  return typeof value === 'string' && value.trim() ? value.trim() : undefined
}

function commandText(item: Item): string {
  const input = item.input
  if (input && typeof input === 'object' && 'command' in input) {
    return String((input as { command: unknown }).command)
  }
  return item.name ?? 'command'
}
