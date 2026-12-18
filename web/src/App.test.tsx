import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import App from './App'
import { notify, resetNotices } from './stores/notices'
import * as api from './lib/api'
import { initialChat } from './lib/events'
import * as terminal from './lib/terminal'
import { resetLayout } from './stores/layout'
import { useSessionStore } from './stores/session'
import { resetTerminals, useTerminalStore } from './stores/terminals'
import { useLayoutStore } from './stores/layout'
import { setPresenceSession } from './lib/presence'

vi.mock('./lib/api', () => ({
  fetchHealth: vi.fn(),
  markSeen: vi.fn(async () => ({})),
  listSessions: vi.fn(),
  listRequests: vi.fn(),
  getQuotas: vi.fn(),
  refreshQuota: vi.fn(),
  getAccount: vi.fn(),
  createSession: vi.fn(),
  getSession: vi.fn(),
  sendMessage: vi.fn(),
  interrupt: vi.fn(),
  respondRequest: vi.fn(),
  fetchHistoryPage: vi.fn(async (id: string, _before: number, signal?: AbortSignal) => ({ events: await api.fetchEvents(id, 0, signal), before: 0, hasMore: false, lastSeq: 0 })), fetchEvents: vi.fn(),
  exportSessionURL: vi.fn((id: string, format: string) => `/api/sessions/${encodeURIComponent(id)}/export?format=${format}`),
  exportSessionMarkdown: vi.fn(async () => ''),
  getFeedback: vi.fn(async () => ({ session: null, messages: {} })),
  UNAUTHORIZED_EVENT: 'gc:unauthorized',
}))

vi.mock('./lib/presence', async (actual) => ({
  ...(await actual<typeof import('./lib/presence')>()),
  setPresenceSession: vi.fn(),
}))

vi.mock('./components/terminal/TerminalView', () => ({
  default: ({ id }: { id: string }) => <div data-testid="terminal-view">{id}</div>,
}))
vi.mock('./lib/terminal', () => ({ listTerminals: vi.fn(), openTerminal: vi.fn(), closeTerminal: vi.fn() }))

const shell = (id: string, cwd: string, over: Partial<terminal.Terminal> = {}): terminal.Terminal => ({
  id, cwd, shell: '/bin/sh', title: cwd.split('/').pop()!, status: 'running', exitCode: 0, createdAt: '', ...over,
})

beforeEach(() => {
  resetNotices()
  history.replaceState(null, '', '/')
  useSessionStore.setState({ activeId: null, sessions: [], chat: initialChat(), updateAvailable: false })
  localStorage.clear()
  sessionStorage.clear()
  resetLayout()
  resetTerminals()
  vi.stubGlobal('WebSocket', undefined)
  vi.mocked(terminal.listTerminals).mockResolvedValue([])
})

function mockApi() {
  vi.mocked(api.fetchHealth).mockResolvedValue('online')
  vi.mocked(api.listSessions).mockResolvedValue([])
  vi.mocked(api.listRequests).mockResolvedValue([])
  vi.mocked(api.getQuotas).mockResolvedValue([])
  vi.mocked(api.getSession).mockRejectedValue(new Error('not found'))
  vi.mocked(api.getAccount).mockImplementation(async (agent) => ({ agent, loggedIn: true, authMode: 'cli' }))
}

describe('App', () => {
  it('offers to reload an updated build without navigating automatically', async () => {
    mockApi()
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    expect(screen.queryByRole('button', { name: 'Reload page' })).toBeNull()
    act(() => useSessionStore.setState({ updateAvailable: true }))
    expect(screen.getByRole('status', { name: 'Update available' })).toHaveTextContent('A new version of DSX is available.')
    expect(screen.getByRole('button', { name: 'Reload page' })).toBeVisible()
  })

  it('dismisses the error toast', async () => {
    mockApi()
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    await new Promise((r) => setTimeout(r, 0))
    act(() => { notify({ kind: 'error', title: 'Fork failed', text: 'boom' }) })
    expect(await screen.findByText('boom')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText('boom')).toBeNull()
  })

  it('keeps the Changes dock on its rail until a session is open, and sizes the grid', async () => {
    mockApi()
    useLayoutStore.setState({ dock: 'changes', widths: { terminal: 520 }, sidebar: false })
    const { container } = render(<App />)
    await screen.findByRole('status', { name: 'online' })
    const layout = container.querySelector('.layout')!
    expect(layout).toHaveAttribute('data-dock', 'closed')
    expect(screen.queryByText('Open a session to see its changes')).toBeNull()
    expect(layout).toHaveAttribute('data-sidebar', 'off')
    act(() => useLayoutStore.setState({ dock: 'terminal' }))
    expect(layout).toHaveAttribute('data-dock', 'terminal')
    expect((layout as HTMLElement).style.getPropertyValue('--dock-w')).toBe('520px')
    expect(screen.getByRole('separator', { name: 'Resize the dock' })).toBeInTheDocument()
    act(() => useLayoutStore.setState({ dock: null, widths: {}, sidebar: true }))
  })

  it('counts requests in focus mode without opening the side columns', async () => {
    mockApi()
    const { container } = render(<App />)
    await screen.findByRole('status', { name: 'online' })
    const layout = () => container.querySelector('.layout')!
    await userEvent.click(screen.getByRole('button', { name: 'Focus' }))
    expect(screen.getByRole('button', { name: 'Focus' })).toHaveAttribute('aria-pressed', 'true')
    expect(layout()).toHaveAttribute('data-focus', 'on')
    expect(layout()).toHaveAttribute('data-dock', 'closed')

    act(() => useSessionStore.setState({
      pendingRequests: [{ id: 'r1', sessionId: 's1', kind: 'permission', state: 'pending', title: 'Run it' }],
    }))
    expect(layout()).toHaveAttribute('data-dock', 'closed')
    expect(screen.getByRole('button', { name: 'Needs attention 1' })).toBeInTheDocument()

    act(() => useSessionStore.setState({ pendingRequests: [] }))
    expect(layout()).toHaveAttribute('data-dock', 'closed')
    await userEvent.click(screen.getByRole('button', { name: 'Focus' }))
    expect(layout()).not.toHaveAttribute('data-focus')
  })

  it('toggles the Overview from the top bar, without offering Focus over it', async () => {
    mockApi()
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    const overview = within(screen.getByRole('banner')).getByRole('button', { name: 'Overview' })
    await userEvent.click(overview)
    expect(overview).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('region', { name: 'Overview' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Focus' })).toBeNull()
    await userEvent.click(overview)
    expect(overview).toHaveAttribute('aria-pressed', 'false')
    expect(screen.queryByRole('region', { name: 'Overview' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Focus' })).toBeInTheDocument()
  })

  it('marks its landmarks: the top bar, the sessions list, and the chat as main', async () => {
    mockApi()
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    const banner = screen.getByRole('banner')
    expect(within(banner).getByRole('heading', { name: 'DSX' })).toBeInTheDocument()
    const main = screen.getByRole('main', { name: 'Chat' })
    expect(main).not.toContainElement(banner)
    expect(within(main).getByRole('heading', { name: 'Start a session' })).toBeInTheDocument()
    const sessions = screen.getByRole('complementary', { name: 'Sessions' })
    expect(main).not.toContainElement(sessions)
    expect(within(sessions).getByRole('heading', { level: 2, name: 'Sessions' })).toBeInTheDocument()
    expect(screen.getAllByRole('main')).toHaveLength(1)
  })

  it('shows connection state from health check', async () => {
    mockApi()
    render(<App />)
    expect(screen.getByRole('heading', { name: 'DSX' })).toBeInTheDocument()
    expect(await screen.findByRole('status', { name: 'online' })).toBeInTheDocument()
  })

  it('links to the sign-in page when the session expired', async () => {
    vi.mocked(api.fetchHealth).mockResolvedValue('unauthorized')
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Signed out' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Sign in' })).toHaveAttribute('href', '/')
  })

  it('keeps asking an unreachable server and recovers on its own', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      mockApi()
      vi.mocked(api.fetchHealth).mockResolvedValueOnce('offline')
      render(<App />)
      expect(await screen.findByText("DSX isn't reachable")).toBeInTheDocument()
      await act(async () => { await vi.advanceTimersByTimeAsync(1100) })
      expect(await screen.findByRole('status', { name: 'online' })).toBeInTheDocument()
      expect(screen.queryByText("DSX isn't reachable")).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows Signed out when the API rejects the login mid-session', async () => {
    mockApi()
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    act(() => { window.dispatchEvent(new Event(api.UNAUTHORIZED_EVENT)) })
    expect(await screen.findByText('Signed out')).toBeInTheDocument()
  })

  it('puts waiting requests and the open session in the tab title', async () => {
    mockApi()
    vi.mocked(api.listSessions).mockResolvedValue([{ id: 's1', agent: 'claude', cwd: '/p', status: 'idle', title: 'fix login' } as never])
    vi.mocked(api.listRequests).mockResolvedValue([{ id: 'r', sessionId: 's1' } as never])
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    await waitFor(() => expect(document.title).toBe('(1) DSX'))
    act(() => useSessionStore.setState({ activeId: 's1' }))
    await waitFor(() => expect(document.title).toBe('(1) fix login · DSX'))
    // the other modes name themselves, not the session left behind
    act(() => useTerminalStore.setState({ terminals: [shell('t1', '/w/api')], loaded: true, activeId: 't1' }))
    act(() => useLayoutStore.getState().setMode('terminal'))
    await waitFor(() => expect(document.title).toBe('(1) api · Terminal · DSX'))
    act(() => useTerminalStore.setState({ activeId: null }))
    await waitFor(() => expect(document.title).toBe('(1) Terminal · DSX'))
    act(() => useLayoutStore.getState().setMode('diagnostics'))
    await waitFor(() => expect(document.title).toBe('(1) Diagnostics · DSX'))
    act(() => useLayoutStore.getState().setMode('server'))
    await waitFor(() => expect(document.title).toBe('(1) Server · DSX'))
  })

  it('counts a turn cut off while asking in the tab title, as the tray lists it', async () => {
    mockApi()
    vi.mocked(api.listSessions).mockResolvedValue([
      { id: 's1', agent: 'claude', cwd: '/p', status: 'interrupted', interruption: { withRequest: true } } as never,
    ])
    vi.mocked(api.listRequests).mockResolvedValue([])
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    await waitFor(() => expect(document.title).toBe('(1) DSX'))
  })

  it('signs out with a form post, after asking', async () => {
    mockApi()
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: 'App menu' }))
    await userEvent.click(screen.getByRole('button', { name: 'Sign out' }))
    expect(screen.getByText('Sign out?')).toBeInTheDocument()
    const confirm = screen.getAllByRole('button', { name: 'Sign out' }).find((b) => b.getAttribute('type') === 'submit')!
    const form = confirm.closest('form')!
    expect(form).toHaveAttribute('method', 'post')
    expect(form).toHaveAttribute('action', '/logout')
  })

  it('says it is connecting before the first health answer', async () => {
    let answer: (h: api.Health) => void = () => {}
    mockApi()
    vi.mocked(api.fetchHealth).mockReturnValueOnce(new Promise((r) => (answer = r)))
    render(<App />)
    expect(screen.getByText('connecting to DSX…')).toBeInTheDocument()
    await act(async () => answer('online'))
    expect(screen.queryByText('connecting to DSX…')).toBeNull()
  })

  it('shows Try now as trying while it asks', async () => {
    mockApi()
    vi.mocked(api.fetchHealth).mockResolvedValueOnce('offline')
    render(<App />)
    await screen.findByText("DSX isn't reachable")
    let answer: (h: api.Health) => void = () => {}
    vi.mocked(api.fetchHealth).mockReturnValueOnce(new Promise((r) => (answer = r)))
    await userEvent.click(screen.getByRole('button', { name: 'Try now' }))
    expect(screen.getByRole('button', { name: 'Trying…' })).toHaveAttribute('aria-busy', 'true')
    await act(async () => answer('online'))
    expect(await screen.findByRole('status', { name: 'online' })).toBeInTheDocument()
  })

  it('marks the tab icon while requests wait', async () => {
    document.head.innerHTML = '<link rel="icon" href="/icon.svg" />'
    mockApi()
    vi.mocked(api.listRequests).mockResolvedValue([{ id: 'r', sessionId: 's1' } as never])
    render(<App />)
    await waitFor(() => expect(document.querySelector('link[rel="icon"]')!.getAttribute('href')).toMatch(/^data:image\/svg/))
    act(() => useSessionStore.setState({ pendingRequests: [] }))
    expect(document.querySelector('link[rel="icon"]')).toHaveAttribute('href', '/icon.svg')
  })

  it('opens the shortcut list from the app menu', async () => {
    mockApi()
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: 'App menu' }))
    await userEvent.click(screen.getByRole('button', { name: 'Keyboard shortcuts' }))
    expect(screen.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument()
  })

  it('renders sessions and streamed items', async () => {
    mockApi()
    vi.mocked(api.listSessions).mockResolvedValue([
      { id: 's1', agent: 'claude', cwd: '/tmp/proj', status: 'idle' },
    ])
    useSessionStore.setState({
      sessions: [{ id: 's1', agent: 'claude', cwd: '/tmp/proj', status: 'idle' }],
      activeId: 's1',
      chat: {
        ...initialChat('idle'),
        order: ['u1', 'a1'],
        items: {
          u1: { id: 'u1', sessionId: 's1', kind: 'user_message', status: 'completed', text: 'hello' },
          a1: { id: 'a1', sessionId: 's1', kind: 'assistant_message', status: 'completed', text: 'echo: hello' },
        },
      },
    })
    render(<App />)
    expect((await screen.findAllByText('/tmp/proj')).length).toBeGreaterThan(0)
    expect(screen.getByRole('heading', { name: 'New Claude session' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Project proj' })).toBeInTheDocument()
    expect(screen.getByText('hello')).toBeInTheDocument()
    expect(screen.getByText('echo: hello')).toBeInTheDocument()
    expect(screen.getByLabelText('Message')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'New session…' })).toBeInTheDocument()
  })

  it('opens the session named in the URL and follows later selections', async () => {
    mockApi()
    vi.mocked(api.fetchEvents).mockResolvedValue([])
    history.replaceState(null, '', '/s/s1')
    render(<App />)
    await vi.waitFor(() => expect(useSessionStore.getState().activeId).toBe('s1'))
    await act(async () => {
      await useSessionStore.getState().selectSession('s2')
    })
    expect(location.pathname).toBe('/s/s2')
    await act(async () => {
      history.back()
      await new Promise((r) => setTimeout(r, 50))
    })
    await vi.waitFor(() => expect(useSessionStore.getState().activeId).toBe('s1'))
  })

  it('tells the server the session it shows, and none while it shows shells', async () => {
    mockApi()
    vi.mocked(api.fetchEvents).mockResolvedValue([])
    history.replaceState(null, '', '/s/s1')
    render(<App />)
    await vi.waitFor(() => expect(setPresenceSession).toHaveBeenLastCalledWith('s1'))
    act(() => useLayoutStore.getState().setMode('terminal'))
    expect(setPresenceSession).toHaveBeenLastCalledWith(null)
    act(() => useLayoutStore.getState().setMode('agents'))
    expect(setPresenceSession).toHaveBeenLastCalledWith('s1')
  })

  it('opens the terminal named in the URL', async () => {
    mockApi()
    vi.mocked(terminal.listTerminals).mockResolvedValue([shell('t1', '/tmp'), shell('t2', '/usr')])
    history.replaceState(null, '', '/t/t2')
    render(<App />)
    await vi.waitFor(() => expect(useLayoutStore.getState().mode).toBe('terminal'))
    await vi.waitFor(() => expect(useTerminalStore.getState().activeId).toBe('t2'))
    act(() => useTerminalStore.getState().select('t1'))
    expect(location.pathname).toBe('/t/t1')
    act(() => useLayoutStore.getState().setMode('agents'))
    expect(location.pathname).toBe('/t/t1')
  })

  it('keeps tool output folded until asked', async () => {
    mockApi()
    useSessionStore.setState({
      activeId: 's1',
      chat: {
        ...initialChat('idle'),
        order: ['c1', 'f1'],
        items: {
          c1: { id: 'c1', sessionId: 's1', kind: 'command', status: 'completed', name: 'Bash', input: { command: 'ls' }, text: 'a\nb\nc' },
          f1: { id: 'f1', sessionId: 's1', kind: 'file_change', status: 'completed', name: 'Edit', path: '/tmp/x.go', diff: '-x\n+y' },
        },
      },
    })
    render(<App />)
    // the command's own line opens its output: no row of its own until asked
    const line = await screen.findByTitle('Output · 3 lines')
    const details = line.closest('details')!
    expect(details).not.toHaveAttribute('open')
    expect(line).toHaveTextContent('ls')
    expect(screen.getByText('Diff · 2 lines').closest('details')).not.toHaveAttribute('open')
    await userEvent.click(line)
    expect(details).toHaveAttribute('open')
  })

  it('does not rescan completed tool output during streaming or composer typing', async () => {
    mockApi()
    render(<App />)
    await screen.findByRole('status', { name: 'online' })
    const output = Array.from({ length: 2000 }, () => 'unchanged completed output').join('\n')
    act(() => useSessionStore.setState({
      activeId: 's1', sessions: [{ id: 's1', agent: 'claude', cwd: '/p', status: 'running' }],
      chat: { ...initialChat('running'), order: ['c1', 'a1'], items: {
        c1: { id: 'c1', sessionId: 's1', kind: 'command', status: 'completed', input: { command: 'ls' }, text: output },
        a1: { id: 'a1', sessionId: 's1', kind: 'assistant_message', status: 'streaming', text: 'start' },
      } },
    }))
    await screen.findByTitle('Output · 2,000 lines')
    let scans = 0
    const split = String.prototype.split
    const spy = vi.spyOn(String.prototype, 'split').mockImplementation(function (this: string, ...args: Parameters<typeof split>) {
      if (String(this) === output && String(args[0]) === '\n') scans++
      return split.apply(this, args)
    })
    try {
      for (let i = 0; i < 20; i++) act(() => useSessionStore.setState((state) => ({
        chat: { ...state.chat, items: { ...state.chat.items, a1: { ...state.chat.items.a1, text: `delta ${i}` } } },
      })))
      await userEvent.type(screen.getByRole('combobox', { name: 'Message' }), 'hello')
      expect(scans).toBe(0)
      act(() => useSessionStore.setState((state) => ({
        chat: { ...state.chat, items: { ...state.chat.items, c1: { ...state.chat.items.c1, text: 'changed\noutput' } } },
      })))
      expect(screen.getByTitle('Output · 2 lines')).toBeInTheDocument()
    } finally {
      spy.mockRestore()
    }
  })

  it('renders tool and reasoning items', async () => {
    mockApi()
    useSessionStore.setState({
      activeId: 's1',
      chat: {
        ...initialChat('running'),
        order: ['r1', 'c1', 'f1', 't1', 's1'],
        items: {
          r1: { id: 'r1', sessionId: 's1', kind: 'reasoning', status: 'completed', text: 'hmm' },
          c1: { id: 'c1', sessionId: 's1', kind: 'command', status: 'completed', name: 'Bash', input: { command: 'ls' }, text: 'a\nb' },
          f1: { id: 'f1', sessionId: 's1', kind: 'file_change', status: 'completed', name: 'Edit', path: '/tmp/x.go' },
          t1: { id: 't1', sessionId: 's1', kind: 'tool_call', status: 'pending', name: 'WebFetch' },
          s1: { id: 's1', sessionId: 's1', kind: 'subagent', status: 'completed', name: 'Task' },
        },
      },
    })
    render(<App />)
    await userEvent.click(await screen.findByText('Thought'))
    expect(await screen.findByText('hmm')).toBeInTheDocument()
    expect(screen.getByText('ls')).toBeInTheDocument()
    // Written from the session folder; the full path is on hover.
    expect(document.querySelector('.item.file > code[title="/tmp/x.go"]')).toHaveTextContent('x.go')
    expect(screen.getByText('WebFetch')).toBeInTheDocument()
    expect(screen.getByText('subagent: Task')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Stop' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Steer' })).toBeInTheDocument()
  })

  it('renders subagent items nested under their parent', async () => {
    mockApi()
    useSessionStore.setState({
      activeId: 's1',
      chat: {
        ...initialChat('idle'),
        order: ['sub', 'child'],
        items: {
          sub: { id: 'sub', sessionId: 's1', kind: 'subagent', status: 'completed', name: 'Task' },
          child: { id: 'child', sessionId: 's1', kind: 'assistant_message', status: 'completed', text: 'working', parentItemId: 'sub' },
        },
      },
    })
    render(<App />)
    expect(await screen.findByText('subagent: Task')).toBeInTheDocument()
    expect(document.querySelector('.subagent-items')?.textContent).toContain('working')
  })

  it('explains an interrupted session without history', async () => {
    mockApi()
    const session = {
      id: 's1', agent: 'claude' as const, cwd: '/tmp/proj', status: 'interrupted' as const,
      interruption: { reason: 'server_restart' },
    }
    vi.mocked(api.listSessions).mockResolvedValue([session])
    useSessionStore.setState({ sessions: [session], activeId: 's1', chat: initialChat('detached') })
    render(<App />)
    expect(await screen.findByText('Turn interrupted')).toBeInTheDocument()
    expect(screen.getByText(/DSX restarted mid-turn/)).toBeInTheDocument()
    expect(document.querySelector('.chat-meta .status')?.textContent).toBe('interrupted')
  })

  it('invites to start a session when none is open', async () => {
    mockApi()
    useSessionStore.setState({ activeId: null })
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Start a session' })).toBeInTheDocument()
    expect(screen.getByText('No sessions yet')).toBeInTheDocument()
  })

  it('switches panes from the pane bar', async () => {
    mockApi()
    vi.mocked(api.listRequests).mockResolvedValue([
      { id: 'r1', sessionId: 's1', kind: 'permission', state: 'pending', title: 'Run' },
    ])
    useSessionStore.setState({ activeId: null })
    render(<App />)
    const views = await screen.findByRole('navigation', { name: 'Views' })
    within(views).getByRole('button', { name: 'Chat' }).click()
    expect(useSessionStore.getState().pane).toBe('chat')
    expect(await within(views).findByRole('button', { name: /^Requests\s*1$/ })).toBeInTheDocument()
  })

  it('keeps the dock collapsed to a rail until a tab is opened', async () => {
    mockApi()
    vi.mocked(api.listRequests).mockResolvedValue([
      { id: 'r1', sessionId: 's1', kind: 'permission', state: 'pending', title: 'Run' },
    ])
    vi.mocked(terminal.listTerminals).mockResolvedValue([shell('t1', '/w/a'), shell('t2', '/w/b', { status: 'exited' })])
    useSessionStore.setState({ activeId: null })
    render(<App />)
    const rail = await screen.findByRole('toolbar', { name: 'Dock' })
    expect(await within(rail).findByRole('button', { name: 'Terminal 1' })).toHaveAttribute('aria-pressed', 'false')
    const requests = within(document.querySelector<HTMLElement>('.topbar')!).getByRole('button', { name: 'Needs attention 1' })
    expect(requests).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Terminals' })).toBeNull()

    await userEvent.click(within(rail).getByRole('button', { name: 'Terminal 1' }))
    const dock = screen.getByRole('region', { name: 'Terminals' })
    expect(within(dock).getByRole('tab', { name: 'a' })).toBeInTheDocument()
    await userEvent.click(requests)
    const inbox = screen.getByRole('dialog', { name: 'Requests' })
    expect(within(inbox).getByRole('complementary', { name: 'Pending requests' })).toBeInTheDocument()
    expect(useLayoutStore.getState().dock).toBe('terminal')
    await userEvent.click(within(inbox).getByRole('button', { name: 'Close requests' }))
    expect(screen.getByRole('region', { name: 'Terminals' })).toBeInTheDocument()
    // The phone's requests pane isn't open, so there is no second, hidden inbox.
    expect(screen.queryAllByRole('complementary', { name: 'Pending requests' })).toHaveLength(0)
  })

  it('opens the dock terminal in terminal mode', async () => {
    mockApi()
    render(<App />)
    await userEvent.click(await screen.findByRole('button', { name: /^Terminal/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Open in terminal mode' }))
    expect(screen.getByRole('radio', { name: /Terminal/ })).toHaveAttribute('aria-checked', 'true')
  })

  it('switches to the terminal workspace, apart from the agents', async () => {
    mockApi()
    vi.mocked(api.listSessions).mockResolvedValue([
      { id: 's1', agent: 'claude', cwd: '/w/proj', status: 'idle' },
    ])
    vi.mocked(terminal.listTerminals).mockResolvedValue([shell('t1', '/w/a')])
    vi.mocked(terminal.openTerminal).mockResolvedValue(shell('t2', '/w/proj'))
    useSessionStore.setState({ activeId: null })
    render(<App />)
    await userEvent.click(await screen.findByRole('radio', { name: /Terminal/ }))
    expect(screen.queryByRole('heading', { name: 'Start a session' })).toBeNull()
    expect(screen.getByRole('navigation', { name: 'Views' })).toBeInTheDocument()
    const ws = screen.getByRole('region', { name: 'Terminals' })
    expect(await within(ws).findByText('Pick a terminal to attach.')).toBeInTheDocument()
    expect(within(ws).getByRole('tab', { name: /a/ })).toHaveTextContent('/w/a')

    await userEvent.click(within(ws).getByRole('button', { name: 'Open terminal in proj' }))
    expect(terminal.openTerminal).toHaveBeenCalledWith({ cwd: '/w/proj' })
    expect(within(ws).getByTestId('terminal-view')).toHaveTextContent('t2')
    expect(within(ws).getByRole('tab', { selected: true })).toHaveTextContent('/w/proj')

    await userEvent.click(screen.getByRole('radio', { name: 'Workspace' }))
    expect(screen.getByRole('heading', { name: 'Start a session' })).toBeInTheDocument()
  })

  it('groups sessions by project with collapse, older and search', async () => {
    mockApi()
    const mk = (i: number, cwd: string, title?: string) => ({
      id: `s${i}`, agent: 'claude' as const, cwd, status: 'idle' as const, title,
      activeAt: new Date(Date.UTC(2026, 8, 1 + i)).toISOString(),
    })
    const sessions = [...Array.from({ length: 7 }, (_, i) => mk(i, '/w/alpha', `alpha ${i}`)), mk(9, '/w/beta', 'beta task')]
    vi.mocked(api.listSessions).mockResolvedValue(sessions)
    vi.mocked(api.createSession).mockResolvedValue(mk(20, '/w/alpha'))
    useSessionStore.setState({ activeId: null })
    render(<App />)
    const alpha = await screen.findByRole('region', { name: 'Project alpha' })
    expect(alpha.querySelectorAll('.session')).toHaveLength(5)
    within(alpha).getByRole('button', { name: /Show 2 more/ }).click()
    expect(await screen.findByRole('button', { name: 'Show less' })).toBeInTheDocument()
    expect(alpha.querySelectorAll('.session')).toHaveLength(7)
    const toggle = screen.getByRole('button', { name: /^alpha\s*\/w\/alpha/ })
    toggle.click()
    await vi.waitFor(() => expect(alpha.querySelectorAll('.session')).toHaveLength(0))
    expect(useSessionStore.getState().groupModes['/w/alpha']).toBe('collapsed')

    useSessionStore.getState().setQuery('beta')
    await vi.waitFor(() => expect(screen.queryByRole('region', { name: 'Project alpha' })).toBeNull())
    expect(within(document.querySelector<HTMLElement>('.sidebar')!).getByText('beta task')).toBeInTheDocument()
    useSessionStore.getState().setQuery('zzz')
    expect(await screen.findByText('No matching sessions')).toBeInTheDocument()
    useSessionStore.getState().setQuery('')

    await userEvent.click(await screen.findByRole('button', { name: 'New session in /w/alpha' }))
    const dialog = screen.getByRole('dialog', { name: 'New session' })
    expect(within(dialog).getByLabelText('Working directory')).toHaveValue('/w/alpha')
    expect(api.createSession).not.toHaveBeenCalled()
    await userEvent.click(within(dialog).getByRole('button', { name: 'New session' }))
    await vi.waitFor(() => expect(api.createSession).toHaveBeenCalledWith('claude', '/w/alpha', undefined))
  })

  it('shows hook runs that stopped the agent or failed, not those that went fine', async () => {
    mockApi()
    useSessionStore.setState({
      activeId: 's1',
      chat: {
        ...initialChat('idle'),
        order: ['h1', 'h2', 'h3', 'h4', 'h5'],
        items: {
          h1: { id: 'h1', sessionId: 's1', kind: 'hook', status: 'completed', name: 'Stop', outcome: 'blocked', text: 'Check your work.' },
          h2: { id: 'h2', sessionId: 's1', kind: 'hook', status: 'streaming', name: 'UserPromptSubmit' },
          h3: { id: 'h3', sessionId: 's1', kind: 'hook', status: 'failed', name: 'PreToolUse', outcome: 'error', text: 'exit 1' },
          h4: { id: 'h4', sessionId: 's1', kind: 'hook', status: 'completed', name: 'Stop', outcome: 'success' },
          h5: { id: 'h5', sessionId: 's1', kind: 'hook', status: 'completed', name: 'SessionStart', outcome: 'success', text: 'context' },
        },
      },
    })
    render(<App />)
    const hooks = await screen.findAllByText(/hook$/)
    expect(hooks.map((h) => h.textContent)).toEqual(['Stop hook', 'PreToolUse hook'])
    const items = document.querySelectorAll('.item.hook')
    expect(items[0].textContent).toContain('blocked')
    expect(items[0].textContent).toContain('Check your work.')
    expect(items[1].textContent).toContain('error')
    expect(items[0].tagName).toBe('DETAILS')
  })

  it('hides finished assistant messages without text', async () => {
    mockApi()
    useSessionStore.setState({
      activeId: 's1',
      chat: {
        ...initialChat('idle'),
        order: ['a1', 'a2', 'a3'],
        items: {
          a1: { id: 'a1', sessionId: 's1', kind: 'assistant_message', status: 'completed', text: 'ok' },
          a2: { id: 'a2', sessionId: 's1', kind: 'assistant_message', status: 'completed', text: '  ' },
          a3: { id: 'a3', sessionId: 's1', kind: 'assistant_message', status: 'streaming' },
        },
      },
    })
    render(<App />)
    await screen.findByText('ok')
    expect(document.querySelectorAll('.item.assistant')).toHaveLength(2)
  })
})
