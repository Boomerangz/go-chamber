import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, onTestFinished, vi } from 'vitest'
import { resetStore, useSessionStore } from '../../stores/session'
import AttentionWindow, { AttentionPanel } from './AttentionWindow'
import { useAttention } from '../../stores/attention'
import * as api from '../../lib/api'
import { useNotices } from '../../stores/notices'

let frame: HTMLIFrameElement
let pip: Window
let requestWindow: ReturnType<typeof vi.fn>
beforeEach(() => {
  vi.spyOn(api, 'fetchEvents').mockResolvedValue([])
  // The overview reads a transcript's tail page: here, all of fetchEvents.
  vi.spyOn(api, 'fetchHistoryPage').mockImplementation(async (id) => ({ events: await api.fetchEvents(id, 0), before: 0, hasMore: false, lastSeq: 0 }))
  vi.spyOn(api, 'markSeen').mockResolvedValue({ id: 's', agent: 'claude', cwd: '/', status: 'idle' })
  useNotices.setState({ notices: [] })
  resetStore()
  useSessionStore.setState({ connection: 'online', requestsStatus: 'ready', sessionsStatus: 'ready' })
  frame = document.createElement('iframe')
  document.body.append(frame)
  pip = frame.contentWindow!
  vi.spyOn(pip, 'close').mockImplementation(() => {})
  requestWindow = vi.fn().mockResolvedValue(pip)
  vi.stubGlobal('documentPictureInPicture', { requestWindow })
})
afterEach(() => { frame.remove(); vi.unstubAllGlobals(); vi.useRealTimers(); vi.restoreAllMocks() })

it('explains unsupported browsers', () => {
  vi.stubGlobal('documentPictureInPicture', undefined)
  render(<AttentionWindow />)
  expect(screen.getByRole('button', { name: 'Open floating panel' })).toBeDisabled()
})

it('opens a live panel, answers in place, and resets when closed', async () => {
  const respond = vi.fn().mockResolvedValue(true)
  useSessionStore.setState({ respond, sessions: [{ id: 's', agent: 'claude', cwd: '/tmp/project', status: 'running' }],
    pendingRequests: [{ id: 'r', sessionId: 's', kind: 'permission', state: 'pending', title: 'Run tests' }] })
  render(<AttentionWindow />)
  fireEvent.click(screen.getByRole('button', { name: 'Open floating panel' }))
  const panel = within(pip.document.body)
  await panel.findByText('Run tests')
  expect(requestWindow).toHaveBeenCalledWith({ width: 420, height: 560 })
  fireEvent.click(panel.getByRole('button', { name: 'Allow' }))
  await act(async () => {})
  expect(respond).toHaveBeenCalledWith('s', 'r', { behavior: 'allow' })
  act(() => useSessionStore.setState({ pendingRequests: [], connection: 'offline' }))
  expect(pip.document.querySelector('.attention-panel > .live-strip')).toHaveTextContent(/live updates paused/)
  expect(panel.queryByText('Run tests')).toBeNull()
  act(() => pip.dispatchEvent(new Event('pagehide')))
  expect(screen.getByRole('button', { name: 'Open floating panel' })).toHaveAttribute('aria-pressed', 'false')
})

it('copies styles and closes the child on unmount', async () => {
  const style = document.createElement('style')
  style.textContent = '.pip-test { color: red; }'
  document.head.append(style)
  const { unmount } = render(<AttentionWindow />)
  fireEvent.click(screen.getByRole('button', { name: 'Open floating panel' }))
  await within(pip.document.body).findByText('Keep the main DSX tab open to receive updates.')
  expect(pip.document.head.textContent).toContain('.pip-test')
  unmount()
  expect(pip.close).toHaveBeenCalled()
  style.remove()
})

it('reports a rejected opening and allows another attempt', async () => {
  requestWindow.mockRejectedValueOnce(new Error('Window denied'))
  render(<AttentionWindow />)
  fireEvent.click(screen.getByRole('button', { name: 'Open floating panel' }))
  await act(async () => {})
  // The reason goes to a notice, not into the top bar.
  expect(useNotices.getState().notices).toMatchObject([{ kind: 'error', title: "Couldn't open the floating panel", text: 'Window denied' }])
  expect(screen.queryByRole('alert')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Open floating panel' }))
  await within(pip.document.body).findByText('Keep the main DSX tab open to receive updates.')
})

it('returns to a session without opening a second panel', async () => {
  const selectSession = vi.fn().mockResolvedValue(undefined)
  const focus = vi.spyOn(window, 'focus').mockImplementation(() => {})
  vi.spyOn(pip, 'focus').mockImplementation(() => {})
  useSessionStore.setState({ selectSession, sessions: [{ id: 's', agent: 'codex', cwd: '/tmp/project', status: 'running', title: 'Fix tests' }] })
  render(<AttentionWindow />)
  const open = screen.getByRole('button', { name: 'Open floating panel' })
  fireEvent.click(open)
  fireEvent.click(await within(pip.document.body).findByRole('button', { name: /Fix tests/ }))
  expect(selectSession).toHaveBeenCalledWith('s')
  expect(focus).toHaveBeenCalled()
  fireEvent.click(open)
  expect(requestWindow).toHaveBeenCalledTimes(1)
  expect(pip.focus).toHaveBeenCalled()
})

it('closes a delayed window if the component has gone away', async () => {
  let resolve!: (win: Window) => void
  requestWindow.mockReturnValue(new Promise<Window>((done) => { resolve = done }))
  const { unmount } = render(<AttentionWindow />)
  fireEvent.click(screen.getByRole('button', { name: 'Open floating panel' }))
  unmount()
  await act(async () => resolve(pip))
  expect(pip.close).toHaveBeenCalled()
})

it('shows the task clock, current action, waiting time and retained result', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(61000)
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'codex', cwd: '/tmp/project', status: 'running', title: 'Fix tests', activeAt: new Date(1000).toISOString() }] })
  const ingest = useAttention.getState().ingest
  ingest({ sessionId: 's', seq: 1, type: 'turn.started' }, 1000)
  ingest({ sessionId: 's', seq: 2, type: 'item.updated', item: { id: 't', sessionId: 's', kind: 'command', status: 'streaming', text: 'make test' } }, 51000)
  render(<AttentionPanel />)
  await act(async () => {})
  expect(screen.getByLabelText('Task elapsed')).toHaveTextContent('1:00')
  expect(screen.getByText('Running make test')).toBeInTheDocument()
  expect(screen.getByLabelText('Action elapsed')).toHaveTextContent('0:10')
  act(() => vi.advanceTimersByTime(2000))
  expect(screen.getByLabelText('Task elapsed')).toHaveTextContent('1:02')
  act(() => {
    const request = { id: 'r', sessionId: 's', kind: 'question' as const, state: 'pending' as const, title: 'Which approach?' }
    ingest({ sessionId: 's', seq: 3, type: 'request.opened', request }, 62000)
    useSessionStore.setState({ pendingRequests: [request] })
  })
  expect(screen.getByText('Waiting for you · answer above')).toBeInTheDocument()
  expect(screen.getByLabelText('Waiting elapsed')).toHaveTextContent('0:01')
  act(() => {
    ingest({ sessionId: 's', seq: 4, type: 'turn.ended', result: { text: 'Fixed tests' } }, 64000)
    useSessionStore.setState({ pendingRequests: [], sessions: [{ id: 's', agent: 'codex', cwd: '/tmp/project', status: 'idle', title: 'Fix tests', endedAt: new Date(64000).toISOString() }] })
  })
  await act(async () => {})
  expect(screen.getByText('Fixed tests')).toBeInTheDocument()
  act(() => vi.advanceTimersByTime(10000))
  expect(screen.getByLabelText('Task elapsed')).toHaveTextContent('1:03')
  fireEvent.click(screen.getByRole('button', { name: 'Mark seen' }))
  expect(screen.queryByText('Fixed tests')).toBeNull()
  expect(api.markSeen).toHaveBeenCalledWith('s')
})

it('heads a card with the session title the sidebar shows, the latest ask beneath it', async () => {
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'codex', cwd: '/tmp/project', status: 'running', title: 'run bash to list the files' }] })
  const ingest = useAttention.getState().ingest
  ingest({ sessionId: 's', seq: 1, type: 'turn.started' }, 1000)
  ingest({ sessionId: 's', seq: 2, type: 'item.updated', item: { id: 'u', sessionId: 's', kind: 'user_message', status: 'completed', text: 'now write the report' } }, 1000)
  render(<AttentionPanel />)
  await act(async () => {})
  const card = document.querySelector('.attention-session')!
  expect(card.querySelector('.attention-session-head')).toHaveTextContent('project · Codex')
  expect(card.querySelector('.attention-task')).toHaveTextContent('run bash to list the files')
  expect(card.querySelector('.attention-latest')).toHaveTextContent('now write the report')
})

it('offers overview without PiP and returns to sessions', () => {
  vi.stubGlobal('documentPictureInPicture', undefined)
  useSessionStore.setState({ pane: 'overview', connection: 'offline' })
  render(<main><AttentionPanel standalone /></main>)
  expect(screen.getByRole('heading', { name: 'Overview' })).toBeVisible()
  expect(screen.getAllByRole('main')).toHaveLength(1)
  expect(screen.queryByText(/Keep the main/)).toBeNull()
  expect(document.querySelector('.attention-panel > .live-strip')).toHaveTextContent(/live updates paused/)
  expect(screen.queryByText(/main tab/)).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Sessions' }))
  expect(useSessionStore.getState().pane).toBe('sessions')
})

const ended = (over: Partial<api.Session> = {}): api.Session => ({ id: 's', agent: 'claude', cwd: '/tmp/project', status: 'idle', title: 'Ship it',
  activeAt: new Date(0).toISOString(), endedAt: new Date(90_000).toISOString(), ...over })

it("shows the server's unseen results after a reload, and Dismiss marks the session seen", async () => {
  vi.mocked(api.fetchEvents).mockResolvedValue([
    { sessionId: 's', seq: 1, type: 'turn.started' },
    { sessionId: 's', seq: 2, type: 'turn.ended', result: { isError: true, error: 'Tests failed' } },
  ])
  useSessionStore.setState({ sessions: [ended({ seen: { at: new Date(10_000).toISOString() } }), ended({ id: 'read', title: 'Read already', seen: { at: new Date(100_000).toISOString() } })] })
  render(<AttentionPanel standalone />)
  expect(await screen.findByText('Tests failed')).toBeInTheDocument()
  expect(screen.getByText('Failed')).toBeInTheDocument()
  // The turn's length comes from the server when this page didn't watch it.
  expect(screen.getByLabelText('Task elapsed')).toHaveTextContent('1:30')
  expect(screen.queryByText('Read already')).toBeNull()
  expect(api.fetchEvents).toHaveBeenCalledTimes(1)
  fireEvent.click(screen.getByRole('button', { name: 'Mark seen' }))
  expect(screen.queryByText('Tests failed')).toBeNull()
  expect(api.markSeen).toHaveBeenCalledWith('s')
})

it('drops a result the owner looked at on another device', async () => {
  useSessionStore.setState({ sessions: [ended()] })
  render(<AttentionPanel standalone />)
  expect(await screen.findByText('Ship it')).toBeInTheDocument()
  act(() => useSessionStore.setState({ sessions: [ended({ seen: { at: new Date(95_000).toISOString() } })] }))
  expect(within(screen.getByRole('region', { name: 'Session activity' })).queryByText('Ship it')).toBeNull()
  expect(screen.getByText('No active tasks or new results')).toHaveClass('attention-empty')
})

it('opens a result and marks it seen; a refused mark brings the card back with a notice', async () => {
  const selectSession = vi.fn().mockResolvedValue(undefined)
  useSessionStore.setState({ selectSession, sessions: [ended()] })
  vi.mocked(api.markSeen).mockRejectedValueOnce(new Error('offline'))
  render(<AttentionPanel standalone />)
  await act(async () => {})
  fireEvent.click(screen.getByRole('button', { name: 'Open result' }))
  expect(selectSession).toHaveBeenCalledWith('s')
  expect(api.markSeen).toHaveBeenCalledWith('s')
  await act(async () => {})
  expect(screen.getByRole('button', { name: 'Open result' })).toBeInTheDocument()
  expect(useNotices.getState().notices).toMatchObject([{ title: "Couldn't mark the result seen", text: 'offline' }])
})

it('follows sessions live instead of refetching every transcript on each change', async () => {
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running' }, { id: 't', agent: 'claude', cwd: '/q', status: 'running' }] })
  render(<AttentionPanel />)
  await act(async () => {})
  expect(api.fetchEvents).toHaveBeenCalledTimes(2)
  for (let i = 0; i < 5; i++) {
    act(() => useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', activeAt: new Date(i).toISOString() }, { id: 't', agent: 'claude', cwd: '/q', status: i % 2 ? 'idle' : 'running', endedAt: new Date(i).toISOString() }] }))
    await act(async () => {})
  }
  expect(api.fetchEvents).toHaveBeenCalledTimes(2)
  // Back from a dropped socket: each followed session catches up once.
  act(() => useSessionStore.setState({ connection: 'offline' }))
  act(() => useSessionStore.setState({ connection: 'online' }))
  await act(async () => {})
  expect(api.fetchEvents).toHaveBeenCalledTimes(4)
})

it('says the session list is loading, then failed with a Retry, and hides counts until it loads', () => {
  const loadSessions = vi.fn().mockResolvedValue(undefined)
  useSessionStore.setState({ sessionsStatus: 'loading', loadSessions })
  const { rerender } = render(<AttentionPanel standalone />)
  expect(screen.getByRole('status')).toHaveTextContent('loading sessions…')
  expect(screen.queryByText(/running ·/)).toBeNull()
  act(() => useSessionStore.setState({ sessionsStatus: 'error', sessionsError: 'boom' }))
  rerender(<AttentionPanel standalone />)
  expect(screen.getAllByRole('alert').some((el) => el.textContent?.includes("Couldn't load sessions: boom"))).toBe(true)
  expect(screen.queryByText(/running ·/)).toBeNull()
  fireEvent.click(screen.getAllByRole('button', { name: 'Retry' }).at(-1)!)
  expect(loadSessions).toHaveBeenCalled()
})

it('counts what waits as the inbox does, cut-off questions included', () => {
  useSessionStore.setState({ sessions: [ended({ status: 'interrupted', interruption: { reason: 'restart', withRequest: true } as api.Session['interruption'] })] })
  render(<AttentionPanel standalone />)
  expect(screen.getByText('0 running · 1 waiting')).toBeInTheDocument()
})

it('counts a running session that waits on the owner as waiting, not also running', () => {
  useSessionStore.setState({
    sessions: [
      { id: 'a', agent: 'claude', cwd: '/tmp/a', status: 'running' },
      { id: 'b', agent: 'claude', cwd: '/tmp/b', status: 'running' },
      { id: 'c', agent: 'claude', cwd: '/tmp/c', status: 'running' },
    ],
    pendingRequests: [
      { id: 'r1', sessionId: 'a', kind: 'permission', state: 'pending', title: 'Run tests' },
      { id: 'r2', sessionId: 'b', kind: 'question', state: 'pending', title: 'Which one?' },
    ],
  })
  render(<AttentionPanel standalone />)
  expect(screen.getByText('1 running · 2 waiting')).toBeInTheDocument()
})

it('says why activity failed to load, with a Retry', async () => {
  vi.mocked(api.fetchEvents).mockRejectedValueOnce(new Error('offline')).mockResolvedValue([])
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', title: 'Busy' }] })
  render(<AttentionPanel standalone />)
  const alert = await screen.findByRole('alert')
  expect(alert).toHaveTextContent("Couldn't load activity: offline")
  fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
  await act(async () => {})
  expect(screen.queryByRole('alert')).toBeNull()
})

it('opens on the first waiting row, so its keys answer it', async () => {
  const request = { id: 'r', sessionId: 's', kind: 'permission' as const, state: 'pending' as const, title: 'Run tests' }
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', title: 'Busy' }], pendingRequests: [request] })
  const toggle = document.createElement('button')
  document.body.append(toggle)
  onTestFinished(() => toggle.remove())
  toggle.focus()
  render(<AttentionPanel standalone />)
  await act(async () => {})
  expect(document.activeElement).toHaveClass('tray-row')
  expect(document.activeElement).toHaveAttribute('data-key', expect.stringMatching(/^s\//))
})

it('leaves focus alone with nothing waiting, and in the floating panel', async () => {
  const request = { id: 'r', sessionId: 's', kind: 'permission' as const, state: 'pending' as const, title: 'Run tests' }
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', title: 'Busy' }] })
  const view = render(<AttentionPanel standalone />)
  await act(async () => {})
  expect(document.activeElement).not.toHaveClass('tray-row')
  view.unmount()
  useSessionStore.setState({ pendingRequests: [request] })
  render(<AttentionPanel />)
  await act(async () => {})
  expect(document.activeElement).not.toHaveClass('tray-row')
})

it('takes the first row that arrives once, and not again after the owner moved on', async () => {
  const request = (id: string) => ({ id, sessionId: 's', kind: 'permission' as const, state: 'pending' as const, title: `Run ${id}` })
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', title: 'Busy' }] })
  render(<AttentionPanel standalone />)
  await act(async () => {})
  act(() => useSessionStore.setState({ pendingRequests: [request('r1')] }))
  expect(document.activeElement).toHaveClass('tray-row')
  ;(document.activeElement as HTMLElement).blur()
  act(() => useSessionStore.setState({ pendingRequests: [request('r1'), request('r2')] }))
  expect(document.activeElement).not.toHaveClass('tray-row')
})

it('shows one clock when the wait began with the task', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(12_000)
  const request = { id: 'r', sessionId: 's', kind: 'permission' as const, state: 'pending' as const, title: 'Run tests', openedAt: new Date(11_000).toISOString() }
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', title: 'Busy', activeAt: new Date(10_000).toISOString() }], pendingRequests: [request] })
  for (const standalone of [true, false]) {
    const view = render(<AttentionPanel standalone={standalone} />)
    await act(async () => {})
    expect(screen.getByLabelText('Task elapsed')).toHaveTextContent('0:02')
    expect(screen.getByRole('button', { name: /Waiting for you/ })).toHaveTextContent(/^Waiting for you · answer above$/)
    expect(screen.queryByLabelText('Waiting elapsed')).toBeNull()
    view.unmount()
  }
})

it("times a wait from the request's own opening and points to it in the inbox", async () => {
  vi.useFakeTimers()
  vi.setSystemTime(65_000)
  const request = { id: 'r', sessionId: 's', kind: 'permission' as const, state: 'pending' as const, title: 'Run tests', openedAt: new Date(5_000).toISOString() }
  useSessionStore.setState({ sessions: [{ id: 's', agent: 'claude', cwd: '/p', status: 'running', title: 'Busy' }], pendingRequests: [request] })
  render(<AttentionPanel standalone />)
  await act(async () => {})
  expect(screen.getByLabelText('Waiting elapsed')).toHaveTextContent('1:00')
  fireEvent.click(screen.getByRole('button', { name: /Waiting for you/ }))
  expect(document.activeElement).toHaveClass('tray-row')
})

it('says a working session runs with the square mark and its word, and marks resting ones', () => {
  useSessionStore.setState({ sessions: [
    { id: 'a', agent: 'claude', cwd: '/tmp/a', status: 'running', title: 'Build it' },
    { id: 'b', agent: 'codex', cwd: '/tmp/b', status: 'idle', title: 'Rest' },
  ] })
  render(<AttentionPanel standalone />)
  const working = screen.getByRole('button', { name: 'Build it' }).closest('article')!
  expect(working.querySelector('.session-status-running')).toHaveTextContent('running')
  expect(screen.queryByRole('button', { name: 'Rest' })).toBeNull()
})

it("names a failed session's agent as every other row does", () => {
  useSessionStore.setState({ sessions: [ended({ agent: 'codex', lastTurnFailed: true })] })
  render(<AttentionPanel standalone />)
  const row = screen.getByRole('region', { name: 'Session activity' })
  expect(within(row).getByText(/project · Codex/)).toBeInTheDocument()
})

it('keeps child and archived requests first, with child waits in the parent context', () => {
  useSessionStore.setState({ sessions: [
    { id: 'parent', agent: 'claude', cwd: '/p', status: 'running', title: 'Parent task' },
    { id: 'child', parentId: 'parent', agent: 'claude', cwd: '/p', status: 'running', title: 'Child task' },
    { id: 'archived', agent: 'claude', cwd: '/p', status: 'idle', title: 'Archived task', archivedAt: new Date().toISOString() },
  ], pendingRequests: [
    { id: 'child-request', sessionId: 'child', kind: 'question', state: 'pending', title: 'Child question' },
    { id: 'archived-request', sessionId: 'archived', kind: 'question', state: 'pending', title: 'Archived question' },
  ] })
  render(<AttentionPanel standalone />)
  expect(screen.getByText('0 running · 2 waiting')).toBeInTheDocument()
  expect(screen.getByText('Child question')).toBeInTheDocument()
  expect(screen.getByText('Archived question')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Child task' })).toBeNull()
  const parent = screen.getByRole('button', { name: 'Parent task' }).closest('article')!
  expect(within(parent).getByText(/Waiting for you/)).toBeInTheDocument()
  expect(screen.getByRole('complementary', { name: 'Pending requests' }).compareDocumentPosition(parent) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('shows unseen failed results and collapses old results without marking them seen', () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-10T12:00:00Z'))
  useSessionStore.setState({ sessions: [
    ended({ id: 'fresh', title: 'Fresh failure', lastTurnFailed: true, endedAt: '2026-01-09T12:00:00Z' }),
    ended({ id: 'old', title: 'Old result', endedAt: '2026-01-01T12:00:00Z' }),
    ended({ id: 'read', title: 'Already read', lastTurnFailed: true, endedAt: '2026-01-09T12:00:00Z', seen: { at: '2026-01-10T00:00:00Z' } }),
  ] })
  render(<AttentionPanel standalone />)
  expect(screen.getByRole('button', { name: 'Fresh failure' })).toBeVisible()
  expect(screen.queryByText('Already read')).toBeNull()
  expect(screen.queryByRole('region', { name: 'Needs a look' })).toBeNull()
  expect(screen.queryByRole('region', { name: 'Idle sessions' })).toBeNull()
  const old = screen.getByText(/Older than 7 days/).closest('details')!
  expect(old).not.toHaveAttribute('open')
  expect(api.markSeen).not.toHaveBeenCalled()
  fireEvent.click(within(old).getByText(/Older than 7 days/))
  expect(screen.getByRole('button', { name: 'Old result' })).toBeVisible()
  expect(api.markSeen).not.toHaveBeenCalled()
  expect(document.querySelector('time[datetime="2026-01-09T12:00:00Z"]')).not.toBeNull()
})

it('keeps archived active work visible and includes unseen child results in parent context', () => {
  const now = Date.now()
  useSessionStore.setState({ sessions: [
    ended({ id: 'parent', title: 'Parent task', status: 'running', archivedAt: new Date(now).toISOString() }),
    ended({ id: 'child', parentId: 'parent', title: 'Child result', endedAt: new Date(now - 1000).toISOString() }),
  ] })
  render(<AttentionPanel standalone />)
  expect(screen.getByRole('button', { name: 'Parent task' })).toBeVisible()
  const child = screen.getByRole('button', { name: 'Child result' }).closest('article')!
  expect(within(child).getByText(/Parent task/)).toBeVisible()
  fireEvent.click(within(child).getByRole('button', { name: 'Mark seen' }))
  expect(api.markSeen).toHaveBeenCalledWith('child')
  expect(screen.getByRole('button', { name: 'Parent task' })).toBeVisible()
})

it('retains archived root and child results through completion until each is seen', async () => {
  const now = new Date().toISOString()
  const parent = ended({ id: 'parent', title: 'Archived parent', status: 'running', archivedAt: now })
  const child = ended({ id: 'child', parentId: 'parent', title: 'Archived child', archivedAt: now, endedAt: now })
  const inherited = ended({ id: 'inherited', parentId: 'parent', title: 'Child of archived parent', endedAt: now })
  useSessionStore.setState({ sessions: [parent, child, inherited] })
  render(<AttentionPanel standalone />)
  await act(async () => {})
  expect(screen.getByRole('button', { name: 'Archived parent' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Archived child' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Child of archived parent' })).toBeVisible()
  act(() => useSessionStore.setState({ sessions: [{ ...parent, status: 'idle', endedAt: now }, child, inherited] }))
  const parentCard = screen.getByRole('button', { name: 'Archived parent' }).closest('article')!
  expect(within(parentCard).getByText('Finished')).toBeVisible()
  fireEvent.click(within(parentCard).getByRole('button', { name: 'Mark seen' }))
  expect(api.markSeen).toHaveBeenCalledWith('parent')
  expect(screen.queryByRole('button', { name: 'Archived parent' })).toBeNull()
  expect(screen.getByRole('button', { name: 'Archived child' })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Child of archived parent' })).toBeVisible()
})

it('also collapses old results in the floating panel', () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-10T12:00:00Z'))
  useSessionStore.setState({ sessions: [ended({ endedAt: '2026-01-01T12:00:00Z' })] })
  render(<AttentionPanel />)
  expect(screen.getByText(/Older than 7 days/).closest('details')).not.toHaveAttribute('open')
  expect(api.markSeen).not.toHaveBeenCalled()
})

it('loads an unseen child result after reload', async () => {
  const now = Date.now()
  vi.mocked(api.fetchEvents).mockImplementation(async (id) => id === 'child' ? [
    { sessionId: id, seq: 1, type: 'turn.started' },
    { sessionId: id, seq: 2, type: 'turn.ended', result: { text: 'Child finished work' } },
  ] : [])
  useSessionStore.setState({ sessions: [
    ended({ id: 'parent', title: 'Parent task', seen: { at: new Date(now).toISOString() } }),
    ended({ id: 'child', parentId: 'parent', title: 'Child task', endedAt: new Date(now - 1000).toISOString() }),
  ] })
  render(<AttentionPanel standalone />)
  expect(await screen.findByText('Child finished work')).toBeVisible()
})
