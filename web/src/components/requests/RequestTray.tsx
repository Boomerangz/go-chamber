import { useLayoutStore } from '../../stores/layout'
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'
import { enter } from '../../lib/motion'
import { basename } from '../../lib/format'
import { agentName } from '../../lib/sessions'
import AgentAvatar from '../AgentAvatar'
import { usePending } from '../../lib/pending'
import { continueSession, type RequestAnswerInput, type Session, type SessionRequest } from '../../lib/api'
import { owesAnswer } from '../../lib/status'
import { fail } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { LoadFailed, Skeleton } from '../ui/Loading'
import { notSent, shortcut } from './answer'
import { leavesSandbox, requestGist } from './gist'
import { describeSuggestions, sessionGrantLabel } from './suggestions'
import './RequestTray.css'
import LiveStrip from '../chat/LiveStrip'
import { failedTo } from '../../lib/failed'

// The kind says what the request requires, as its block does ("Requires approval").
const kindLabel: Record<string, string> = { permission: 'Approval', question: 'Answer', elicitation: 'Input' }

const keyOf = (r: SessionRequest) => `${r.sessionId}/${r.id}`

// whereOf names the asking session as the owner finds it among several
// agents: which agent, in which project, then its title.
const whereOf = (s: Session) => [agentName[s.agent], basename(s.cwd), s.title].filter(Boolean).join(' · ')

function SessionPlace({ session }: { session: Session }) {
  const where = whereOf(session)
  return (
    <span className="request-session" title={where}>
      <AgentAvatar agent={session.agent} small />
      {where}
    </span>
  )
}

// Action names the control that sent the answer, so only it reads "…ing".
type Action = 'allow' | 'session' | 'deny'

// RequestTray is the global inbox of blocking requests across all sessions.
// Permissions are answered in place; questions and forms open their session.
export default function RequestTray({ batch = false, onOpenSession }: { batch?: boolean; onOpenSession?: (id: string) => void }) {
  const selectSession = useSessionStore((s) => s.selectSession)
  const openSession = onOpenSession ?? selectSession
  const requests = useSessionStore((s) => s.pendingRequests)
  const status = useSessionStore((s) => s.requestsStatus)
  const loadError = useSessionStore((s) => s.requestsError)
  const loadRequests = useSessionStore((s) => s.loadRequests)
  const sessions = useSessionStore((s) => s.sessions)
  // Turns cut off (a restart, a crash) while they waited for the owner: the
  // request went with them, but the owner still owes them an answer.
  const owed = sessions.filter(owesAnswer)
  const [selected, setSelected] = useState<Set<SessionRequest>>(new Set())
  const [batchErrors, setBatchErrors] = useState(0)
  // The batch takes only commands whose lines show all that Allow grants.
  const eligible = requests.filter((r) => r.kind === 'permission' && hasCommand(r) && shownWhole(r))
  const queued = batch ? eligible.filter((r) => selected.has(r)) : []
  const [allowSelected, approving] = usePending(async () => {
    const { respond } = useSessionStore.getState()
    const retry = new Set<SessionRequest>()
    for (const r of queued) {
      const stillPending = useSessionStore.getState().pendingRequests.includes(r)
      if (stillPending && !(await respond(r.sessionId, r.id, { behavior: 'allow' }))) retry.add(r)
    }
    setSelected(retry)
    setBatchErrors(retry.size)
  })
  const pick = (r: SessionRequest, checked: boolean) => {
    setBatchErrors(0)
    const next = new Set(queued)
    if (checked) next.add(r)
    else next.delete(r)
    setSelected(next)
  }

  // waiting says whether a line still asks: not being answered and not
  // leaving (an answered line stays in the DOM while it animates out).
  const live = useRef(requests)
  useEffect(() => {
    live.current = requests
  }, [requests])
  const waiting = (el: HTMLElement) => {
    const key = el.dataset.key ?? ''
    return (
      el.isConnected &&
      el.closest('li')?.getAttribute('aria-busy') !== 'true' &&
      live.current.some((r) => keyOf(r) === key)
    )
  }

  const none = requests.length === 0 && owed.length === 0
  const { region, setEmpty, onFocus, settle } = useTrayFocus(none)

  // This is what needs the owner: until it loaded, an empty inbox would be
  // a false all-clear.
  const failed = status === 'error' && (
    <LoadFailed onRetry={() => void loadRequests()}>{failedTo('load requests', loadError)}</LoadFailed>
  )
  if (none) {
    if (status === 'loading')
      return (
        <div className="tray-empty" ref={setEmpty} tabIndex={-1} onFocus={onFocus}>
          <Skeleton rows={2} label="loading requests" />
        </div>
      )
    if (failed)
      return (
        <div className="tray-empty" ref={setEmpty} tabIndex={-1} onFocus={onFocus}>
          {failed}
        </div>
      )
    return (
      <>
        <LiveStrip />
        <p className="tray-empty" ref={setEmpty} tabIndex={-1} onFocus={onFocus}>
          No pending requests
        </p>
      </>
    )
  }
  return (
    <aside className="request-tray panel" aria-label="Pending requests" ref={region} tabIndex={-1} onFocus={onFocus}>
      <h2 className="section-title">
        Waiting for you <span className="badge">{requests.length + owed.length}</span>
      </h2>
      {/* while live updates are down, what is listed may be stale */}
      <LiveStrip />
      {failed}
      {batch && (eligible.length >= 2 || queued.length > 0) && <div className="tray-batch">
        <button type="button" className="btn btn-xs" aria-busy={approving || undefined} disabled={queued.length === 0}
          onClick={() => void allowSelected()}>
          {approving ? 'Allowing…' : `Allow once (${queued.length} selected)`}
        </button>
        {batchErrors > 0 && <span role="alert">{batchErrors} approvals could not be sent</span>}
      </div>}
      <ul>
        <AnimatePresence initial={false}>
          {requests.map((r) => (
            <TrayLine
              key={keyOf(r)}
              request={r}
              session={sessions.find((s) => s.id === r.sessionId)}
              waiting={waiting}
              settle={settle}
              batchLocked={approving || queued.includes(r)}
              selected={queued.includes(r)}
              onPick={batch && (eligible.length >= 2 || selected.has(r)) && eligible.includes(r) ? (checked) => pick(r, checked) : undefined}
              approving={approving}
              openSession={openSession}
            />
          ))}
          {owed.map((s) => (
            <OwedLine key={`owed/${s.id}`} session={s} openSession={openSession} />
          ))}
        </AnimatePresence>
      </ul>
    </aside>
  )
}

// TrayLine is one request. While its answer is on its way the line dims and
// holds its buttons; once it went through it stays held until it leaves the
// queue, or until the hold times out (the live socket may be down), when it
// says it was sent and waits on the agent.
function TrayLine({
  request: r,
  session,
  waiting,
  settle,
  batchLocked,
  selected,
  onPick,
  approving,
  openSession,
}: {
  request: SessionRequest
  session: Session | undefined
  waiting: (el: HTMLElement) => boolean
  // settle takes focus when no line is left to move on to.
  settle: () => void
  batchLocked: boolean
  selected: boolean
  onPick?: (checked: boolean) => void
  approving: boolean
  openSession: (id: string) => void
}) {
  const respond = useSessionStore((s) => s.respond)
  const arrive = enter(useReducedMotion() ?? false, 'margin')
  const nativeScope = session?.agent === 'native' && r.kind === 'permission' ? r.prompt : undefined
  const perSession = r.payload?.suggestions != null || session?.agent === 'codex' || session?.agent === 'antigravity' || !!nativeScope
  const [acting, setActing] = useState<Action | null>(null)
  const [error, setError] = useState<string | null>(null)
  // Deny takes a second step here as on the request's own block: a reason
  // the agent reads, and no single key that turns a request down.
  const [denying, setDenying] = useState(false)
  const [reason, setReason] = useState('')
  const rowRef = useRef<HTMLButtonElement>(null)
  const [run, sending, stillWaiting] = usePending(
    async (action: Action, a: RequestAnswerInput) => {
      setActing(action)
      setError(null)
      let failure: string | null = null
      try {
        if ((await respond(r.sessionId, r.id, a)) === false) failure = notSent()
      } catch (err) {
        failure = notSent(err)
      }
      if (failure === null) return true
      setError(failure)
      setActing(null)
      return false
    },
    { holdOnSuccess: true },
  )

  // answer sends the line's answer. Focus stays on the line until the
  // outcome is known; once it went through, the keyboard moves on to the
  // next line still waiting, or with none left stays in the tray.
  const answer = async (action: Action, a: RequestAnswerInput, row: HTMLElement | null) => {
    const line = row?.closest('li') ?? null
    const rows = [...(row?.closest('ul')?.querySelectorAll<HTMLElement>('.tray-row') ?? [])]
    if ((await run(action, a)) !== true) return
    const focused = document.activeElement
    if (!row || !(focused === null || focused === document.body || line?.contains(focused))) return
    const next = nextRow(rows, rows.indexOf(row), waiting)
    if (next) next.focus()
    else settle()
  }

  const key = keyOf(r)
  const tool = r.payload?.toolName
  const input = r.payload?.input
  const target = input?.command || input?.file_path || input?.path
  const gist = typeof target === 'string' && target.trim() ? target : requestGist(r)
  const suggestions = describeSuggestions(r.payload?.suggestions)
  const grants = nativeScope ? [nativeScope] : suggestions
  const details = useId()
  // Allow belongs where what it allows is in view: a command is on the
  // line whole; a plan or an edit is not, and is reviewed in its session.
  const review = r.kind === 'permission' && !shownWhole(r) ? () => openSession(r.sessionId) : undefined
  return (
    <motion.li className={sending ? 'answering' : undefined} aria-busy={sending || undefined} {...arrive}>
      <button
        ref={rowRef}
        className="tray-row"
        data-key={key}
        onClick={() => openSession(r.sessionId)}
        onKeyDown={(e) => {
          if (onTrayKey(e, r, perSession, answer, () => setDenying(true), batchLocked || sending, review)) e.preventDefault()
        }}
      >
        <span className={`request-kind kind-${r.kind}`}>{kindLabel[r.kind] ?? r.kind}{r.kind === 'permission' && tool && ` · ${tool}`}</span>
        <span className={r.kind === 'permission' && !review ? 'request-label whole' : 'request-label'} title={gist} id={details}>
          {r.kind === 'permission' && target ? <code dir="auto">{gist}</code> : gist}
        </span>
        {session && <SessionPlace session={session} />}
      </button>
      {r.kind === 'permission' && (
        <TrayActions
          perSession={perSession}
          sessionLabel={sessionGrantLabel(suggestions, tool)}
          details={details}
          review={review}
          disabled={batchLocked}
          grants={grants}
          acting={sending ? acting : null}
          denying={denying}
          onDeny={() => setDenying((v) => !v)}
          onAnswer={(action, a, el) =>
            void answer(action, a, el.closest('li')?.querySelector<HTMLElement>('.tray-row') ?? null)
          }
        />
      )}
      {r.kind === 'permission' && denying && (
        <form
          className="deny-form tray-deny"
          onSubmit={(e) => {
            e.preventDefault()
            void answer('deny', { behavior: 'deny', message: reason }, rowRef.current)
          }}
        >
          <input
            className="field"
            aria-label="Deny reason"
            aria-describedby={details}
            placeholder="Reason (optional)"
            autoFocus
            disabled={batchLocked || sending}
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== 'Escape') return
              e.preventDefault()
              e.stopPropagation()
              setDenying(false)
              setReason('')
              rowRef.current?.focus()
            }}
          />
          <button type="submit" className="btn btn-xs btn-danger" {...busyProps(sending ? acting : null, 'deny', batchLocked)}>
            {sending && acting === 'deny' ? 'Denying…' : 'Confirm deny'}
          </button>
        </form>
      )}
      {(onPick || selected) && <label className="tray-pick">
        <input type="checkbox" checked={selected} disabled={approving || sending || !onPick} aria-describedby={details}
          onChange={(e) => onPick?.(e.target.checked)} />
        Select for one-time approval
      </label>}
      {error && (
        <p className="error tray-error" role="alert">
          {error}
        </p>
      )}
      {stillWaiting && !sending && !error && (
        <p className="tray-waiting" role="status">
          sent · waiting for agent
        </p>
      )}
    </motion.li>
  )
}

// OwedLine is a session whose turn was cut off while it waited for the
// owner: it opens the session, or continues it in place.
function OwedLine({ session, openSession }: { session: Session; openSession: (id: string) => void }) {
  const arrive = enter(useReducedMotion() ?? false, 'margin')
  // The line leaves once the session runs again; until then Continue holds.
  const [resume, continuing] = usePending(
    async () => {
      try {
        await continueSession(session.id)
        return true
      } catch (err) {
        fail("Couldn't continue the session", err)
        return false
      }
    },
    { holdOnSuccess: true },
  )
  // What the stopped request asked leads, as a live one's gist does.
  const asked = session.interruption?.request?.trim() || 'stopped while waiting for you'
  return (
    <motion.li {...arrive}>
      <button className="tray-row" data-key={`owed/${session.id}`} onClick={() => openSession(session.id)}>
        <span className="request-kind kind-interrupted">Interrupted</span>
        <span className="request-label" title={asked}>
          {asked}
        </span>
        <SessionPlace session={session} />
      </button>
      <div className="tray-actions">
        <button className="btn btn-xs btn-primary" aria-busy={continuing} onClick={() => void resume()}>
          {continuing ? 'Continuing…' : 'Continue'}
        </button>
      </div>
    </motion.li>
  )
}

// useTrayFocus keeps focus that is in the tray in the tray, never dropped
// to the page: with no line left to move on to after a keyboard answer it
// rests on the tray (settle), and when what held it leaves (its line
// answered here or elsewhere, the list giving way to the empty tray) it
// moves to the tray, or to what the tray says once empty. Not to a line:
// a stray key would answer it.
function useTrayFocus(none: boolean) {
  const region = useRef<HTMLElement | null>(null)
  const empty = useRef<HTMLElement | null>(null)
  const held = useRef<Element | null>(null)
  const setEmpty = useCallback((el: HTMLElement | null) => void (empty.current = el), [])
  const onFocus = useCallback((e: { target: Element }) => void (held.current = e.target), [])
  const settle = useCallback(() => (region.current ?? empty.current)?.focus(), [])
  const recover = useCallback(() => {
    const was = held.current
    const active = document.activeElement
    if (!was || was.isConnected || (active && active !== document.body)) return
    held.current = null
    settle()
  }, [settle])
  // A list that gives way to another root, or a line that leaves once its
  // exit has played (no render of the tray marks that).
  useLayoutEffect(() => recover())
  useEffect(() => {
    const el = region.current
    if (!el || typeof MutationObserver !== 'function') return
    const watch = new MutationObserver(recover)
    watch.observe(el, { childList: true, subtree: true })
    return () => watch.disconnect()
  }, [none, recover])
  return { region, setEmpty, onFocus, settle }
}

// shownWhole says whether a permission's line shows all that Allow would
// allow: a command is printed whole, and a request with no input has only
// its title. Anything else (a plan, an edit's diff, the permissions a
// grant asks for) is on its own block.
function shownWhole(r: SessionRequest): boolean {
  const input = r.payload?.input as Record<string, unknown> | undefined
  // Permissions asked for (a grant, or a command that wants more than its
  // sandbox) are listed on the request's own block.
  if (r.payload?.permissions != null || leavesSandbox(input)) return false
  if (hasCommand(r)) return true
  return Object.keys(input ?? {}).length === 0
}

function hasCommand(r: SessionRequest): boolean {
  const command = r.payload?.input?.command
  return typeof command === 'string' && !!command.trim()
}

// nextRow is the waiting line after `at`, else the nearest one above it.
function nextRow(rows: HTMLElement[], at: number, waiting: (el: HTMLElement) => boolean): HTMLElement | undefined {
  for (let i = at + 1; i < rows.length; i++) if (waiting(rows[i]!)) return rows[i]
  for (let i = at - 1; i >= 0; i--) if (waiting(rows[i]!)) return rows[i]
  return undefined
}

type Answer = (action: Action, a: RequestAnswerInput, row: HTMLElement | null) => Promise<void>

// onTrayKey answers the focused permission (A allow, S allow for session;
// D opens the deny reason) and moves between requests with the arrows. It
// reports whether it handled the key.
function onTrayKey(e: KeyboardEvent<HTMLButtonElement>, r: SessionRequest, perSession: boolean, answer: Answer, deny: () => void, locked: boolean, review?: () => void): boolean {
  if (e.altKey || e.ctrlKey || e.metaKey) return false
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    const rows = [...(e.currentTarget.closest('ul')?.querySelectorAll<HTMLButtonElement>('.tray-row') ?? [])]
    rows[rows.indexOf(e.currentTarget) + (e.key === 'ArrowDown' ? 1 : -1)]?.focus()
    return true
  }
  if (e.repeat || locked || r.kind !== 'permission' || !useLayoutStore.getState().characterShortcuts) return false
  const key = shortcut(e)
  const row = e.currentTarget
  if (review && (key === 'a' || (key === 's' && perSession))) review()
  else if (key === 'a') void answer('allow', { behavior: 'allow' }, row)
  else if (key === 's' && perSession) void answer('session', { behavior: 'allow', allowForSession: true }, row)
  else if (key === 'd') deny()
  else return false
  return true
}

// busyProps marks the control that sent the answer and holds the rest.
function busyProps(acting: Action | null, self: Action, locked: boolean) {
  return { 'aria-busy': acting === self || undefined, disabled: locked || (acting !== null && acting !== self) }
}

function TrayActions(props: {
  perSession: boolean
  disabled: boolean
  sessionLabel: string
  details: string
  grants: string[]
  acting: Action | null
  denying: boolean
  // review opens the session of a request whose substance is not on the line.
  review?: () => void
  onDeny: () => void
  onAnswer: (action: Action, a: RequestAnswerInput, el: HTMLElement) => void
}) {
  const { acting } = props
  const keys = useLayoutStore((s) => s.characterShortcuts)
  return (
    <div className="tray-actions">
      {props.review && (
        <button className="btn btn-xs btn-primary" aria-describedby={props.details} disabled={props.disabled || acting !== null} onClick={props.review}>
          Review
        </button>
      )}
      {!props.review && <button
        className="btn btn-xs btn-primary"
        aria-keyshortcuts={keys ? 'A' : undefined}
        aria-describedby={props.details}
        {...busyProps(acting, 'allow', props.disabled)}
        onClick={(e) => props.onAnswer('allow', { behavior: 'allow' }, e.currentTarget)}
      >
        {acting === 'allow' ? 'Allowing…' : 'Allow'}
        {keys && !acting && <kbd aria-hidden="true">a</kbd>}
      </button>}
      {props.perSession && !props.review && (
        <button
          className="btn btn-xs"
          aria-keyshortcuts={keys ? 'S' : undefined}
          aria-describedby={props.grants.length ? `${props.details}-grants` : props.details}
          {...busyProps(acting, 'session', props.disabled)}
          onClick={(e) => props.onAnswer('session', { behavior: 'allow', allowForSession: true }, e.currentTarget)}
        >
          {acting === 'session' ? 'Allowing…' : props.sessionLabel}
          {keys && !acting && <kbd aria-hidden="true">s</kbd>}
        </button>
      )}
      <button
        className="btn btn-xs btn-danger"
        aria-keyshortcuts={keys ? 'D' : undefined}
        aria-describedby={props.details}
        aria-expanded={props.denying}
        disabled={props.disabled || acting !== null}
        onClick={props.onDeny}
      >
        Deny
        {keys && !acting && <kbd aria-hidden="true">d</kbd>}
      </button>
      {props.perSession && props.grants.length > 0 && (
        <p className="tray-grants" id={`${props.details}-grants`}>{props.grants.join(' · ')}</p>
      )}
    </div>
  )
}
