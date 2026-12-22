import AgentAvatar from '../AgentAvatar'
import { ChevronDown, Ellipsis, GitCompareArrows, NotebookPen, Plus, Search, Target, X } from 'lucide-react'
import { motion, useReducedMotion } from 'motion/react'
import { icon } from '../icon'
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react'
import type { AgentKind, SearchHit, Session } from '../../lib/api'
import {
  archivedSessions,
  CHATS_GROUP,
  compactRelativeTime,
  containsSession,
  goneFolders,
  groupSessions,
  matchesQuery,
  matchingTree,
  sessionTitle,
  snippetParts,
  visibleInGroup,
  type GroupMode,
  type ProjectSessionNode,
  type SessionGroup,
} from '../../lib/sessions'
import type { SessionNode } from '../../lib/tree'
import { settle } from '../../lib/motion'
import { useJustFinished } from '../../lib/finished'
import { owesAnswer, sessionFailed, shownStatus } from '../../lib/status'
import StatusMark from './StatusMark'
import { useNow } from '../../lib/now'
import { isUnseen } from '../../lib/visits'
import { useSessionStore } from '../../stores/session'
import { LoadFailed, LoadingLine, Skeleton } from '../ui/Loading'
import SessionMenu from './SessionMenu'
import SessionGitContext from './SessionGitContext'
import { failedTo } from '../../lib/failed'
import { stableOrder } from '../../lib/stable-order'
import { openMultiRunGroup, openNewChatDraft, openProjectKnowledge, useOverlay } from '../shell/overlay'

const RECENT = 5

const agentName: Record<AgentKind, string> = { claude: 'Claude', codex: 'Codex', opencode: 'OpenCode', antigravity: 'Antigravity', native: 'Native' }
const rowPinned = (node: ProjectSessionNode) => node.multiRun?.pinned ?? !!node.session.pinned
const failedIn = (node: SessionNode): boolean => sessionFailed(node.session) || node.children.some(failedIn)
const rowKey = (node: ProjectSessionNode) => node.multiRun ? `run:${node.multiRun.id}` : node.session.id

// SessionList shows sessions grouped by project folder. Each group is
// collapsed or shows a preview that can grow in batches.
export default function SessionList({ onCreateIn, headerAction }: { onCreateIn: (cwd: string) => void; headerAction?: ReactNode }) {
  const sessions = useSessionStore((s) => s.sessions)
  const activeId = useSessionStore((s) => s.activeId)
  const query = useSessionStore((s) => s.query)
  const setQuery = useSessionStore((s) => s.setQuery)
  const groupModes = useSessionStore((s) => s.groupModes)
  const setGroupMode = useSessionStore((s) => s.setGroupMode)
  const pending = useSessionStore((s) => s.pendingRequests)
  const selectSession = useSessionStore((s) => s.selectSession)
  const searchHits = useSessionStore((s) => s.searchHits)
  const searchMessages = useSessionStore((s) => s.searchMessages)
  const status = useSessionStore((s) => s.sessionsStatus)
  const loadError = useSessionStore((s) => s.sessionsError)
  const loadSessions = useSessionStore((s) => s.loadSessions)
  const searchingMessages = useSessionStore((s) => s.searching)
  const searchError = useSessionStore((s) => s.searchError)
  // Relative times ("4m ago") must not freeze.
  const now = useNow(60_000)
  const input = useRef<HTMLInputElement>(null)

  const searching = query.trim() !== ''

  // Message search runs on the server, a moment after typing stops.
  useEffect(() => {
    const timer = setTimeout(() => void searchMessages(query), 250)
    return () => clearTimeout(timer)
  }, [query, searchMessages])
  // Groups keep their place while the page is open: a new folder comes in
  // on top, the others stay where the owner last saw them.
  const groups = useMemo(() => {
    const stable = (gs: ReturnType<typeof groupSessions>) => stableOrder.by('groups', gs, (g) => g.cwd)
    if (!searching) return stable(groupSessions(sessions, true))
    // Keep parents of matching children so the tree stays intact.
    const ids = new Set<string>()
    for (const session of sessions) {
      if (!matchesQuery(session, query)) continue
      ids.add(session.id)
      if (session.parentId) ids.add(session.parentId)
    }
    const withParents = sessions.filter((s) => ids.has(s.id))
    return stable(groupSessions(withParents))
  }, [sessions, query, searching])

  const chatGroup = groups.find((group) => group.cwd === CHATS_GROUP)
  const projectsOnly = groups.filter((group) => group.cwd !== CHATS_GROUP)
  const pinned = projectsOnly.flatMap((g) => g.nodes.filter(rowPinned))
  const projects = projectsOnly.map((g) => {
    const nodes = g.nodes.filter((n) => !rowPinned(n))
    const running = nodes.some(workingIn)
    return { ...g, nodes, count: nodes.length, running }
  })

  // A folder that is gone takes no new session.
  const gone = useMemo(() => goneFolders(sessions), [sessions])

  // A session already listed for its title isn't listed again under messages.
  const shownIds = useMemo(
    () => new Set(searching ? sessions.filter((s) => matchesQuery(s, query)).map((s) => s.id) : []),
    [sessions, query, searching],
  )

  // Archived matches show in their own fold below: they count as found.
  const archivedFound = useMemo(() => (searching ? matchingTree(archivedSessions(sessions), query).length : 0), [sessions, query, searching])
  const hits = searchHits.filter((h) => !shownIds.has(h.sessionId))

  // A turn cut off while it asked (a restart, a crash) still owes the owner
  // an answer: it counts as one waiting request until it is continued.
  const pendingBySession = useMemo(() => {
    const m = new Map<string, number>()
    for (const r of pending) m.set(r.sessionId, (m.get(r.sessionId) ?? 0) + 1)
    for (const s of sessions) if (owesAnswer(s) && !m.has(s.id)) m.set(s.id, 1)
    return m
  }, [pending, sessions])

  return (
    <>
      <div className="sidebar-search-bar">
        <div className="session-search">
          <Search {...icon(14)} />
          <input
            ref={input}
            type="search"
            aria-label="Search sessions"
            placeholder="Search…"
            title="Search sessions (/)"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== 'Escape') return
              // The first Escape clears, the next one leaves the field.
              e.preventDefault()
              if (query) setQuery('')
              else e.currentTarget.blur()
            }}
          />
          {query && (
            <button
              type="button"
              className="btn btn-ghost btn-icon search-clear"
              aria-label="Clear search"
              title="Clear search"
              onClick={() => {
                setQuery('')
                input.current?.focus()
              }}
            >
              <X {...icon(14)} />
            </button>
          )}
        </div>
        {headerAction}
      </div>
      <div className="groups">
        {status === 'loading' && sessions.length === 0 && <Skeleton rows={4} label="loading sessions" />}
        {/* the open session may be known on its own: the rest still failed */}
        {status === 'error' && (
          <LoadFailed onRetry={() => void loadSessions()}>{failedTo('load sessions', loadError)}</LoadFailed>
        )}
        {(!searching || chatGroup) && <Group
          group={chatGroup ?? { cwd: CHATS_GROUP, name: 'Chats', nodes: [], count: 0, running: false, activeAt: 0 }}
          mode={searching ? 'all' : groupModes[CHATS_GROUP] ?? 'recent'}
          searching={searching}
          activeId={activeId}
          pendingBySession={pendingBySession}
          onMode={(mode) => setGroupMode(CHATS_GROUP, mode)}
          onSelect={(id) => void selectSession(id)}
          onCreateIn={openNewChatDraft}
          gone={false}
          now={now}
        />}
        {pinned.length > 0 && (
          <section className="group" aria-label="Pinned sessions">
            <header className="group-header"><span className="group-name">Pinned</span></header>
            <ul className="sessions">
              {pinned.map((node, i) => (
                <ProjectRow key={rowKey(node)} node={node} place={i} activeId={activeId}
                  pendingBySession={pendingBySession} onSelect={(id) => void selectSession(id)} now={now} />
              ))}
            </ul>
          </section>
        )}
        {projects.map((g) => (
          <Group
            key={g.cwd}
            group={g}
            mode={searching ? 'all' : groupModes[g.cwd] ?? 'recent'}
            searching={searching}
            activeId={activeId}
            pendingBySession={pendingBySession}
            onMode={(mode) => setGroupMode(g.cwd, mode)}
            onSelect={(id) => void selectSession(id)}
            onCreateIn={onCreateIn}
            gone={gone.has(g.cwd)}
            now={now}
          />
        ))}
        {searching && searchingMessages && <LoadingLine>searching messages…</LoadingLine>}
        {searching && !searchingMessages && searchError && (
          <LoadFailed onRetry={() => void searchMessages(query)}>{failedTo('search messages', searchError)}</LoadFailed>
        )}
        {searching && (
          <MessageHits
            hits={hits}
            sessions={sessions}
            activeId={activeId}
            onSelect={(id) => void selectSession(id)}
          />
        )}
        {status === 'ready' && groups.length === 0 && (!searching || (!searchingMessages && !searchError && hits.length === 0)) && (
          <p className="sessions-empty">{!searching ? 'No sessions yet' : archivedFound > 0 ? 'Only archived sessions match' : 'No matching sessions'}</p>
        )}
      </div>
    </>
  )
}

function Group(props: {
  group: SessionGroup
  mode: GroupMode
  searching: boolean
  activeId: string | null
  pendingBySession: Map<string, number>
  onMode: (mode: GroupMode) => void
  onSelect: (id: string) => void
  onCreateIn: (cwd: string) => void
  // gone is set when the group's folder no longer exists.
  gone: boolean
  now: number
}) {
  const { mode, activeId } = props
  const [extra, setExtra] = useState(0)
  const rowsId = useId()
  const toggle = useRef<HTMLButtonElement>(null)
  const showLess = () => {
    setExtra(0)
    toggle.current?.focus()
  }
  const chat = props.group.cwd === CHATS_GROUP
  const recent = chat ? 3 : RECENT
  // What waits for the owner leads its group, then the most recent.
  const group = useMemo(() => {
    const waits = (n: SessionNode) => (pendingIn(n, props.pendingBySession) > 0 ? 0 : 1)
    const ranked = [...props.group.nodes].sort((a, b) => waits(a) - waits(b))
    const nodes = chat
      ? stableOrder.by(`group-rows:${props.group.cwd}`, ranked, rowKey).sort((a, b) => Number(rowPinned(b)) - Number(rowPinned(a)))
      : ranked
    return { ...props.group, nodes }
  }, [chat, props.group, props.pendingBySession])
  const open = mode !== 'collapsed'
  const active = activeId !== null && group.nodes.some((node) => containsSession(node, activeId))
  const { shown, hidden } = visibleInGroup(group, props.searching ? 'all' : open ? 'recent' : 'collapsed', recent + extra, activeId)
  const waiting = group.nodes.reduce((n, node) => n + pendingIn(node, props.pendingBySession), 0)
  const unseen = group.nodes.reduce((n, node) => n + unseenIn(node, activeId), 0)
  const createLabel = chat ? 'New chat' : `New session in ${group.cwd}`

  return (
    <section className={chat ? 'group group-chats' : 'group'} data-mode={props.searching ? 'all' : open ? 'recent' : 'collapsed'} aria-label={chat ? 'Chats' : `Project ${group.name}`}>
      <div className="group-header">
        <button
          ref={toggle}
          className="group-toggle"
          aria-expanded={open}
          aria-controls={rowsId}
          aria-current={!open && active ? 'true' : undefined}
          title={chat ? undefined : group.cwd}
          onClick={() => {
            setExtra(0)
            props.onMode(open ? 'collapsed' : 'recent')
          }}
          disabled={props.searching}
        >
          <ChevronDown {...icon(14)} className="icon chevron" />
          <span className="group-name">{group.name}</span>
          {!chat && <span className="sr-only"> {group.cwd}</span>}
          {/* an empty Chats group is only the way to start one: "(0)" there
              read as no sessions at all */}
          {!(chat && group.count === 0) && <span className="group-count">{group.count}</span>}
          {group.running && <span className="live-dot" title="A session is running" />}
          {unseen > 0 && (
            <span className="group-unseen" title={`${unseen} changed since you last looked`}>
              {unseen}<span className="sr-only"> new</span>
            </span>
          )}
          {waiting > 0 && (
            <span className="badge" title="Waiting for you">
              {waiting}
            </span>
          )}
        </button>
        {!chat && !props.gone && <ProjectActions cwd={group.cwd} />}
        {!props.gone && (
          <button
            className="btn btn-ghost btn-icon group-new"
            aria-label={createLabel}
            title={createLabel}
            aria-haspopup="dialog"
            onClick={() => props.onCreateIn(group.cwd)}
          >
            <Plus {...icon(16)} />
          </button>
        )}
      </div>
      <ul id={rowsId} className="sessions" hidden={shown.length === 0}>
        {shown.map((node, i) => <ProjectRow key={rowKey(node)} node={node} place={i} {...props} />)}
      </ul>
      {!props.searching && open && (hidden > 0 || extra > 0) && (
        <div className="group-pagination">
          <button type="button" className="group-more" aria-controls={rowsId} onClick={hidden > 0 ? () => setExtra(extra + recent) : showLess}>
            {hidden > 0 ? `Show ${Math.min(hidden, recent)} more` : 'Show less'}
          </button>
          {hidden > 0 && extra > 0 && (
            <button type="button" className="group-more" aria-controls={rowsId} onClick={showLess}>Show less</button>
          )}
        </div>
      )}
    </section>
  )
}

function ProjectActions({ cwd }: { cwd: string }) {
  const id = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const actions = useRef<HTMLDivElement>(null)
  const openKnowledge = () => {
    actions.current?.hidePopover()
    trigger.current?.focus({ preventScroll: true })
    openProjectKnowledge(cwd)
  }
  return <>
    <button ref={trigger} type="button" className="btn btn-ghost btn-icon group-project-actions"
      aria-label={`Project actions for ${cwd}`} title="Project actions" popoverTarget={id}>
      <Ellipsis {...icon(16)} />
    </button>
    <div ref={actions} className="project-actions" id={id} popover="auto">
      <button type="button" className="btn btn-ghost" autoFocus aria-haspopup="dialog" onClick={openKnowledge}>
        <NotebookPen {...icon(14)} /> Project knowledge
      </button>
    </div>
  </>
}

function pendingIn(node: SessionNode, bySession: Map<string, number>): number {
  return (bySession.get(node.session.id) ?? 0) + node.children.reduce((n, c) => n + pendingIn(c, bySession), 0)
}

function workingIn(node: SessionNode): boolean {
  const session = node.session
  return session.status === 'running' || !!session.backgroundTasks || session.goal?.status === 'active' ||
    node.children.some(workingIn)
}

function unseenIn(node: SessionNode, activeId: string | null): number {
  const own = node.session.id !== activeId && isUnseen(node.session) ? 1 : 0
  return own + node.children.reduce((n, c) => n + unseenIn(c, activeId), 0)
}

// useScrolledIntoView keeps the open session's row on screen when the open
// session changes from elsewhere (a link, a notification, the tray). It
// scrolls once the list has laid out (a group unfolding to show the row
// comes first), and a row on a hidden pane (a phone showing the chat)
// waits until its pane shows. While the list still settles (the footer
// loading below shrinks it), the row is put back in view on each resize,
// until the owner scrolls the list themselves.
function useScrolledIntoView(active: boolean) {
  const ref = useRef<HTMLButtonElement>(null)
  const pane = useSessionStore((s) => s.pane)
  const owed = useRef(false)
  useEffect(() => {
    owed.current = active
  }, [active])
  useEffect(() => {
    if (!owed.current) return
    let stopSettling = () => {}
    const frame = requestAnimationFrame(() => {
      const el = ref.current
      if (!el || el.checkVisibility?.() === false) return
      el.scrollIntoView?.({ block: 'nearest' })
      owed.current = false
      stopSettling = keepInView(el)
    })
    return () => {
      cancelAnimationFrame(frame)
      stopSettling()
    }
  }, [active, pane])
  return ref
}

// SETTLE is how long after scrolling to it a row is kept in view while the
// list around it still changes size.
const SETTLE_MS = 3000
const OWNER_SCROLLS = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const

// keepInView scrolls el back into view whenever its scroller resizes, for a
// short while and until the owner scrolls; it returns the way to stop.
function keepInView(el: HTMLElement): () => void {
  const scroller = scrollParent(el)
  if (!scroller || typeof ResizeObserver === 'undefined') return () => {}
  const observer = new ResizeObserver(() => el.scrollIntoView?.({ block: 'nearest' }))
  observer.observe(scroller)
  const stop = () => {
    observer.disconnect()
    clearTimeout(timer)
    for (const type of OWNER_SCROLLS) scroller.removeEventListener(type, stop)
  }
  const timer = setTimeout(stop, SETTLE_MS)
  for (const type of OWNER_SCROLLS) scroller.addEventListener(type, stop, { passive: true })
  return stop
}

function scrollParent(el: HTMLElement): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const y = getComputedStyle(p).overflowY
    if (y === 'auto' || y === 'scroll') return p
  }
  return null
}

type RowProps = {
  // place is the row's index among its siblings.
  place: number
  activeId: string | null
  pendingBySession: Map<string, number>
  onSelect: (id: string) => void
  now: number
}

function ProjectRow(props: RowProps & { node: ProjectSessionNode }) {
  const run = props.node.multiRun
  return run ? <MultiRunRow {...props} run={run} /> : <SessionRow {...props} depth={0} />
}

function MultiRunRow({ node, run, activeId, pendingBySession, place, now }: RowProps & {
  node: ProjectSessionNode
  run: NonNullable<ProjectSessionNode['multiRun']>
}) {
  const comparing = useOverlay((s) => s.overlay === 'multi-run' && s.multiRunGroup === run.id)
  const active = comparing || (activeId !== null && containsSession(node, activeId))
  const ref = useScrolledIntoView(active)
  const reduced = useReducedMotion() ?? false
  const waiting = pendingIn(node, pendingBySession)
  const unseen = unseenIn(node, activeId)
  const status = shownStatus({ status: workingIn(node) ? 'running' : 'idle', waiting, started: true, failed: failedIn(node) })
  const count = `${run.members} runs`
  const description = `run-activity-${run.id}`
  return (
    <motion.li layout={active ? false : 'position'} layoutDependency={place} transition={settle(reduced)}>
      <button
        ref={ref}
        className={active ? 'session active' : 'session'}
        aria-current={active ? 'true' : undefined}
        aria-label={`${run.name} · ${count}`}
        aria-describedby={description}
        data-run-group={run.id}
        onClick={() => openMultiRunGroup(run.cwd, run.id)}
      >
        <GitCompareArrows {...icon(16)} />
        <span className="session-text">
          <span className="session-title" title={run.name}>{run.name}</span>
          <span className="session-meta" id={description}>
            <StatusMark shown={status} />
            {waiting > 0 && <span className="badge" title="Requests waiting for you">{waiting}</span>}
            {unseen > 0 && <span className="session-unseen" title="Changed since you last opened it">new</span>}
            <span className="session-branch">{count}</span>
            <span className="session-time">{compactRelativeTime(node.session.activeAt ?? node.session.createdAt, new Date(now))}</span>
          </span>
        </span>
      </button>
    </motion.li>
  )
}

function SessionRow(props: RowProps & { node: SessionNode; depth: number }) {
  const s = props.node.session
  const [childrenOpen, setChildrenOpen] = useState(false)
  const query = useSessionStore((st) => st.query)
  const revealChildren = query.trim() !== '' || props.node.children.some((child) => props.activeId !== null && containsSession(child, props.activeId))
  const expanded = childrenOpen || revealChildren
  const childrenId = useId()
  const waiting = props.pendingBySession.get(s.id) ?? 0
  const reduced = useReducedMotion() ?? false
  // The open session knows whether its turn failed; a failure isn't "done".
  const failed = useSessionStore((st) => sessionFailed(s) || (st.activeId === s.id && !!st.chat.lastTurnFailed))
  const finished = useJustFinished(s.status, failed)
  const shown = shownStatus({ status: s.status, started: !!s.nativeId, waiting, failed, finished })
  const active = s.id === props.activeId
  const ref = useScrolledIntoView(active)
  const title = sessionTitle(s)
  const meta = useId()
  const unseen = !active && isUnseen(s)
  return (
    // A row slides only when its place in its list changes (a waiting one
    // moving up); when the page above shifts it (the phone's form unfolding),
    // it moves at once with its group's header instead of sliding after it.
    // The open row is pinned by scroll anchoring, so it must not slide too.
    <motion.li
      layout={active ? false : 'position'}
      layoutDependency={props.place}
      transition={settle(reduced)}
      className={props.depth > 0 ? 'session-child' : undefined}
    >
      <button
        ref={ref}
        className={active ? 'session active' : 'session'}
        aria-current={active ? 'true' : undefined}
        aria-label={`${title} · ${agentName[s.agent]}`}
        aria-describedby={meta}
        data-session={s.id}
        onClick={() => props.onSelect(s.id)}
      >
        <AgentAvatar agent={s.agent} small />
        <span className="session-text">
          <span className="session-title" title={title}>
            {title}
          </span>
          <span className="session-meta" id={meta}>
            <StatusMark shown={shown} />
            {waiting > 0 && (
              <span className="badge" title="Requests waiting for you">
                {waiting}
              </span>
            )}
            {unseen && (
              <span className="session-unseen" title="Changed since you last opened it">
                new
              </span>
            )}
            {s.worktree && (
              <span
                className="session-branch"
                data-removed={s.worktree.removed || undefined}
                title={s.worktree.removed ? `Worktree removed · branch ${s.worktree.branch} kept` : `In a worktree on ${s.worktree.branch} · ${s.worktree.path}`}
              >
                {s.worktree.branch.replace(/^chamber\//, '')}
              </span>
            )}
            {s.folderGone && (
              <span className="session-gone" title={`Folder ${s.cwd} no longer exists`}>
                gone
              </span>
            )}
            {s.forkOf && (
              <span className="session-fork" title="Forked from another session">
                fork
              </span>
            )}
            {s.goal && <span className="session-goal" data-goal={s.goal.status} title={s.goal.objective}
              role="img" aria-label={`Goal ${s.goal.status === 'budgetLimited' ? 'budget reached' : s.goal.status}`}>
              <Target {...icon(13)} />
            </span>}
            <span className="session-time">{compactRelativeTime(s.activeAt ?? s.createdAt, new Date(props.now))}</span>
          </span>
        </span>
      </button>
      <SessionMenu session={s} />
      {s.hasGitContextSources && <SessionGitContext session={s} />}
      {props.node.children.length > 0 && <button type="button" className="subsessions-toggle" aria-expanded={expanded}
        aria-controls={expanded ? childrenId : undefined} disabled={revealChildren} onClick={() => setChildrenOpen(!childrenOpen)}>
        <ChevronDown {...icon(12)} className="chevron" />
        {props.node.children.length} {props.node.children.length === 1 ? 'subsession' : 'subsessions'}
        {pendingIn(props.node, props.pendingBySession) > waiting && <span className="badge">{pendingIn(props.node, props.pendingBySession) - waiting} waiting</span>}
      </button>}
      {props.node.children.length > 0 && expanded && (
        <ul className="sessions" id={childrenId}>
          {props.node.children.map((child, i) => (
            <SessionRow key={child.session.id} {...props} node={child} depth={props.depth + 1} place={i} />
          ))}
        </ul>
      )}
    </motion.li>
  )
}

function MessageHits(props: {
  hits: SearchHit[]
  sessions: Session[]
  activeId: string | null
  onSelect: (id: string) => void
}) {
  const rows = props.hits
    .map((hit) => ({ hit, session: props.sessions.find((s) => s.id === hit.sessionId) }))
    .filter((r): r is { hit: SearchHit; session: Session } => r.session !== undefined)
  if (rows.length === 0) return null
  return (
    <section className="message-hits" aria-label="Message matches">
      <h3 className="section-title">In messages</h3>
      <ul className="sessions">
        {rows.map(({ hit, session }) => (
          <li key={hit.sessionId}>
            <button
              className={session.id === props.activeId ? 'session hit active' : 'session hit'}
              aria-current={session.id === props.activeId ? 'true' : undefined}
              onClick={() => props.onSelect(session.id)}
            >
              <AgentAvatar agent={session.agent} small />
              <span className="session-text">
                <span className="session-title" title={sessionTitle(session)}>
                  {sessionTitle(session)}
                </span>
                <span className="snippet">
                  {snippetParts(hit.snippet).map((p, i) => (p.match ? <mark key={i}>{p.text}</mark> : p.text))}
                </span>
                <span className="session-meta">
                  <span title={session.cwd}>{session.cwd.split('/').filter(Boolean).pop()}</span>
                  {hit.kind && hit.kind !== 'user_message' && hit.kind !== 'assistant_message' && (
                    <span className="search-kind-badge">· {hit.kind.replace('_', ' ')}</span>
                  )}
                  {hit.matches > 1 && <span>· {hit.matches} messages</span>}
                </span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
