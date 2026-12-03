import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react'
import { ServerPage, ServerSummary } from './components/server/ServerMonitor'
import { useServerMetrics } from './components/server/useServerMetrics'
import { monitorBrowser } from './lib/diagnostics'
import DiffPanel from './components/changes/DiffPanel'
import { ContextPanel } from './components/chat/NativeContext'
import Chat from './components/chat/Chat'
import EmptyChat from './components/chat/EmptyChat'
import NotifyToggle from './components/notify/NotifyToggle'
import SoundToggle from './components/notify/SoundToggle'
import RequestTray from './components/requests/RequestTray'
import Sidebar from './components/sessions/Sidebar'
import { DockRail, DockSplitter, HealthStatus, ModeSwitch, PaneBar, ShowSessions, SidebarSplitter, SignOut } from './components/shell/Shell'
import { useSidebarShown } from './components/shell/sidebarShown'
import Notices from './components/shell/Notices'
import UpdateBanner from './components/shell/UpdateBanner'
import Hotkeys from './components/shell/Hotkeys'
import AttentionWindow, { AttentionPanel } from './components/shell/AttentionWindow'
import { openShortcuts } from './components/shell/overlay'
import { toggleOverview } from './lib/overview'
import { useRouteSync } from './components/shell/routeSync'
import { Focus } from 'lucide-react'
import OverviewToggle from './components/shell/OverviewToggle'
import { icon } from './components/icon'
import { LoadingLine } from './components/ui/Loading'
import { fetchHealth, UNAUTHORIZED_EVENT, type Health } from './lib/api'
import { setAttentionIcon } from './lib/favicon'
import { usePending } from './lib/pending'
import { setPresenceSession } from './lib/presence'
import { useMedia } from './components/chat/useMedia'
import { sessionTitle } from './lib/sessions'
import { attentionTitle } from './lib/title'
import { unseenCount } from './lib/visits'
import { useWaitingCount } from './lib/waiting'
import { hasNativeSession, hasProjectSession, settleRestoredDock, useLayoutStore, useLayoutVars, visibleDock } from './stores/layout'
import { useSessionStore } from './stores/session'
import { followSessions, useTerminalStore } from './stores/terminals'

const DiagnosticsPage = lazy(() => import('./components/diagnostics/DiagnosticsPage'))
const GitBoard = lazy(() => import('./components/issues/GitBoard'))
const TerminalPanel = lazy(() => import('./components/terminal/TerminalPanel'))
const TerminalWorkspace = lazy(() => import('./components/terminal/TerminalWorkspace'))

export default function App() {
  const [health, retryHealth] = useHealth()
  const serverMetrics = useServerMetrics(health === 'online')
  const sessions = useSessionStore((s) => s.sessions)
  const activeId = useSessionStore((s) => s.activeId)
  const hasNative = useSessionStore(hasNativeSession)
  const hasProject = useSessionStore(hasProjectSession)
  const pane = useSessionStore((s) => s.pane)
  const loadSessions = useSessionStore((s) => s.loadSessions)
  const loadRequests = useSessionStore((s) => s.loadRequests)
  const loadQuotas = useSessionStore((s) => s.loadQuotas)
  const connect = useSessionStore((s) => s.connect)
  const createSession = useSessionStore((s) => s.createSession)
  const mode = useLayoutStore((s) => s.mode)
  const focus = useLayoutStore((s) => s.focus)
  const toggleFocus = useLayoutStore((s) => s.toggleFocus)
  const pending = useWaitingCount()
  const chosenDock = useLayoutStore((s) => s.dock)
  const dock = visibleDock({ dock: chosenDock, focus }, pending, hasProject, hasNative)
  const sidebar = useSidebarShown()
  const layoutVars = useLayoutVars(dock)
  const loadTerminals = useTerminalStore((s) => s.load)

  useAttentionTitle()
  usePresenceSession()
  const [tryNow, trying] = usePending(retryHealth)

  useEffect(() => {
    if (health === 'online') {
      void loadSessions()
      void loadRequests().then(() => settleRestoredDock(useSessionStore.getState().pendingRequests.length))
      void loadQuotas()
      void loadTerminals()
      connect()
    }
  }, [health, loadSessions, loadRequests, loadQuotas, loadTerminals, connect])

  useEffect(() => monitorBrowser(), [])
  useEffect(() => followSessions(), [])

  useRouteSync(health === 'online')

  return (
    <div className="app" data-chat={health === 'online' && mode === 'agents' && pane === 'chat' && activeId ? true : undefined}>
      <header className="topbar">
        <div className="brand">
          <h1>go-chamber</h1>
          {health === 'online' && pane !== 'issues' && <ShowSessions />}
        </div>
        {health === 'online' && <ModeSwitch />}
        <div className="topbar-end">
          {health === 'online' && <ServerSummary state={serverMetrics} />}
          <HealthStatus health={health} />
          {health === 'online' && mode === 'agents' && pane !== 'overview' && pane !== 'issues' && (
            <button
              type="button"
              className="btn btn-ghost focus-toggle"
              aria-pressed={focus}
              title={focus ? 'Show sessions and dock (f)' : 'Only the chat, until an agent needs you (f)'}
              onClick={toggleFocus}
            >
              <Focus {...icon(16)} className="icon bar-icon" />
              <span className="bar-label">Focus</span>
            </button>
          )}
          {health === 'online' && <OverviewToggle pressed={mode === 'agents' && pane === 'overview'} onClick={toggleOverview} />}
          {health === 'online' && <AttentionWindow />}
          {health === 'online' && <span className="bar-rule" aria-hidden="true" />}
          {health === 'online' && <NotifyToggle />}
          {health === 'online' && <SoundToggle />}
          {health === 'online' && <span className="bar-rule" aria-hidden="true" />}
          {health === 'online' && (
            <button
              type="button"
              className="btn btn-ghost btn-icon shortcuts-help"
              aria-label="Keyboard shortcuts"
              title="Keyboard shortcuts (?)"
              onClick={openShortcuts}
            >
              ?
            </button>
          )}
          {health === 'online' && <SignOut className="signout" />}
        </div>
      </header>
      {health === 'online' && <UpdateBanner />}
      {health === 'unauthorized' && (
        <main className="notice panel">
          <h2>Signed out</h2>
          <p>
            <a href="/">Sign in</a> with the access token go-chamber printed at startup.
          </p>
        </main>
      )}
      {health === null && (
        <main className="notice">
          <LoadingLine>connecting to go-chamber…</LoadingLine>
        </main>
      )}
      {health === 'offline' && (
        <main className="notice panel">
          <h2>go-chamber isn't reachable</h2>
          <p>The server may be restarting. This page reconnects on its own as soon as it answers.</p>
          <p>
            <button type="button" className="btn" aria-busy={trying || undefined} onClick={() => void tryNow()}>
              {trying ? 'Trying…' : 'Try now'}
            </button>
          </p>
        </main>
      )}
      {health === 'online' && mode === 'server' && <ServerPage state={serverMetrics} />}
      {health === 'online' && mode === 'diagnostics' && (
        <Suspense fallback={<LoadingLine>loading diagnostics…</LoadingLine>}><DiagnosticsPage /></Suspense>
      )}
      {health === 'online' && mode === 'terminal' && (
        <main className="layout term-layout" aria-label="Terminal">
          <Suspense fallback={<LoadingLine>loading terminals…</LoadingLine>}><TerminalWorkspace sessions={sessions} /></Suspense>
        </main>
      )}
      {health === 'online' && mode === 'agents' && (
        <>
          {pane === 'issues' ? <Suspense fallback={<LoadingLine>loading issues and pull requests…</LoadingLine>}><GitBoard /></Suspense>
            : pane === 'overview' ? <AttentionPanel standalone /> : <div className="layout" data-pane={pane} data-dock={dock ?? 'closed'} data-focus={focus ? 'on' : undefined} data-sidebar={sidebar ? undefined : 'off'} style={layoutVars}>
            <Sidebar sessions={sessions} onCreate={(agent, cwd, branch, existing) => (existing ? createSession(agent, cwd, branch, true, true) : createSession(agent, cwd, branch, true))} />
            <SidebarSplitter />
            {activeId ? <Chat key={activeId} /> : <EmptyChat />}
            <div className="dock">
              {dock && <DockSplitter dock={dock} />}
              {dock && (
                <div className="dock-body">
                  {dock === 'requests' ? (
                    <RequestTray />
                  ) : dock === 'changes' ? (
                    <DiffPanel key={activeId} sessionId={activeId} />
                  ) : dock === 'context' ? (
                    <ContextPanel />
                  ) : (
                    <Suspense fallback={<LoadingLine>loading terminals…</LoadingLine>}><TerminalPanel sessionId={activeId} /></Suspense>
                  )}
                </div>
              )}
              <DockRail />
            </div>
            <div className="requests-pane">{pane === 'requests' && <RequestTray />}</div>
            <div className="changes-pane">{pane === 'changes' && <DiffPanel key={activeId} sessionId={activeId} />}</div>
            <div className="context-pane">{pane === 'context' && <ContextPanel mobile />}</div>
          </div>}
          {pane !== 'issues' && <PaneBar />}
        </>
      )}
      <Notices />
      {health === 'online' && <Hotkeys />}
    </div>
  )
}

const HEALTH_RETRY_MS = [1000, 2000, 5000, 10_000]

// useHealth asks the server whether it is up and keeps asking while it isn't:
// a page opened during a restart recovers without a reload. It also asks
// again at once when the device wakes or the network returns.
function useHealth(): [Health | null, () => Promise<void>] {
  const [health, setHealth] = useState<Health | null>(null)
  const attempt = useRef(0)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const check = useCallback(function check(): Promise<void> {
    if (timer.current) clearTimeout(timer.current)
    timer.current = null
    return fetchHealth().then((h) => {
      setHealth(h)
      if (h === 'offline') {
        const delay = HEALTH_RETRY_MS[Math.min(attempt.current++, HEALTH_RETRY_MS.length - 1)]
        timer.current = setTimeout(check, delay)
      } else {
        attempt.current = 0
      }
    })
  }, [])
  useEffect(() => {
    void check()
    const wake = () => {
      if (document.visibilityState !== 'hidden' && timer.current) {
        attempt.current = 0
        void check()
      }
    }
    const signedOut = () => setHealth('unauthorized')
    window.addEventListener('online', wake)
    window.addEventListener(UNAUTHORIZED_EVENT, signedOut)
    document.addEventListener('visibilitychange', wake)
    return () => {
      if (timer.current) clearTimeout(timer.current)
      window.removeEventListener('online', wake)
      window.removeEventListener(UNAUTHORIZED_EVENT, signedOut)
      document.removeEventListener('visibilitychange', wake)
    }
  }, [check])
  const retry = useCallback(() => {
    attempt.current = 0
    return check()
  }, [check])
  return [health, retry]
}

// usePresenceSession tells the server which session this page shows the
// owner, for its pushes: none while it shows shells or diagnostics, nor on
// a phone's other panes.
function usePresenceSession() {
  const activeId = useSessionStore((s) => s.activeId)
  const pane = useSessionStore((s) => s.pane)
  const mode = useLayoutStore((s) => s.mode)
  const narrow = useMedia('(max-width: 720px)')
  const shown = mode === 'agents' && (pane === 'chat' || !narrow) ? activeId : null
  useEffect(() => setPresenceSession(shown), [shown])
}

// useAttentionTitle keeps the tab title and icon saying what needs the owner.
function useAttentionTitle() {
  const pending = useWaitingCount()
  const running = useSessionStore((s) => s.sessions.some((x) => x.status === 'running'))
  const sessionName = useSessionStore((s) => {
    const active = s.sessions.find((x) => x.id === s.activeId)
    return active ? sessionTitle(active) : undefined
  })
  // Terminal and Diagnostics name themselves, not the session left behind.
  const mode = useLayoutStore((s) => s.mode)
  const terminalName = useTerminalStore((s) => s.terminals.find((t) => t.id === s.activeId)?.title)
  const session =
    mode === 'terminal' ? (terminalName ? `${terminalName} · Terminal` : 'Terminal') : mode === 'diagnostics' ? 'Diagnostics' : sessionName
  const unseen = useSessionStore((s) => unseenCount(s.sessions, s.activeId))
  useEffect(() => {
    document.title = attentionTitle({ pending, running, session, unseen })
    setAttentionIcon(pending > 0)
  }, [pending, running, session, unseen])
}

