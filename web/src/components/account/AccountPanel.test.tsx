import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AccountPanel, { Accounts } from './AccountPanel'
import { lastError, resetNotices } from '../../stores/notices'
import * as api from '../../lib/api'
import { resetStore, useSessionStore } from '../../stores/session'
import { resetCLIs, useCLIs } from '../../lib/clis'
import { useAccountChecks } from './checks'

vi.mock('../../lib/api', () => ({
  getAccount: vi.fn(),
  startLogin: vi.fn(),
  getNativeCredentials: vi.fn().mockResolvedValue({
    openrouter: { configured: false, source: 'none', managed: false, canImport: false },
    codex: { configured: false, source: 'none' },
  }),
}))

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.resetAllMocks()
  resetNotices()
  resetStore()
  useAccountChecks.setState({ failed: {} })
  resetCLIs()
})

const out = { agent: 'codex', loggedIn: false } as api.AccountInfo
const challenge = { loginId: 'l1', userCode: 'ABCD', url: 'https://example.com/device' } as api.LoginChallenge

async function startSignIn() {
  vi.mocked(api.getAccount).mockResolvedValue(out)
  vi.mocked(api.startLogin).mockResolvedValue(challenge)
  render(<AccountPanel agent="codex" />)
  await userEvent.click(await screen.findByRole('button', { name: 'Sign in to Codex CLI' }))
  expect(await screen.findByText('ABCD')).toBeTruthy()
}

describe('AccountPanel', () => {
  it('names Codex and says it is signed out beside its sign-in button, as Claude reads', async () => {
    vi.mocked(api.getAccount).mockResolvedValue(out)
    const { container } = render(<AccountPanel agent="codex" />)
    expect(await screen.findByRole('button', { name: 'Sign in to Codex CLI' })).toBeInTheDocument()
    expect(container.querySelector('.signed-in')).toHaveTextContent('Codex not signed in')
  })

  it('says a missing CLI is missing, and how to install it, instead of offering to sign in', async () => {
    vi.mocked(api.getAccount).mockResolvedValue({ agent: 'codex', loggedIn: false, cliMissing: true })
    render(<AccountPanel agent="codex" />)
    expect(await screen.findByText('Codex CLI not found on PATH')).toBeInTheDocument()
    expect(screen.getByText('npm install -g @openai/codex')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Sign in to Codex CLI' })).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('shows the account once the device-code login completes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await startSignIn()
    vi.mocked(api.getAccount).mockResolvedValue({ ...out, loggedIn: true, email: 'dev@example.com', plan: 'plus' })
    await vi.advanceTimersByTimeAsync(3000)
    expect(await screen.findByText(/Signed in as dev@example.com/)).toBeTruthy()
    expect(screen.queryByText('ABCD')).toBeNull()
  })

  it('checks the account before offering to sign in', async () => {
    let resolve!: (a: api.AccountInfo) => void
    vi.mocked(api.getAccount).mockReturnValue(new Promise((r) => (resolve = r)))
    render(<AccountPanel agent="codex" />)
    expect(screen.getByText('checking Codex account…')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Sign in to Codex CLI' })).toBeNull()
    await act(async () => resolve({ ...out, loggedIn: true, email: 'dev@example.com' }))
    expect(screen.getByText(/Signed in as dev@example.com/)).toBeInTheDocument()
    expect(screen.queryByText('checking Codex account…')).toBeNull()
  })

  it('shows the code request in progress', async () => {
    vi.mocked(api.getAccount).mockResolvedValue(out)
    let resolve!: (c: api.LoginChallenge) => void
    vi.mocked(api.startLogin).mockReturnValue(new Promise((r) => (resolve = r)))
    render(<AccountPanel agent="codex" />)
    await userEvent.click(await screen.findByRole('button', { name: 'Sign in to Codex CLI' }))
    const busy = screen.getByRole('button', { name: 'Requesting code…' })
    expect(busy).toHaveAttribute('aria-busy', 'true')
    await userEvent.click(busy)
    expect(api.startLogin).toHaveBeenCalledTimes(1)
    await act(async () => resolve(challenge))
    expect(screen.getByText('ABCD')).toBeInTheDocument()
  })

  it('copies the device code', async () => {
    const user = userEvent.setup()
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    await startSignIn()
    await user.click(screen.getByRole('button', { name: 'Copy code' }))
    expect(writeText).toHaveBeenCalledWith('ABCD')
    expect(await screen.findByText('copied')).toBeInTheDocument()
  })

  it('cancels a sign-in', async () => {
    await startSignIn()
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByText('ABCD')).toBeNull()
    expect(screen.getByRole('button', { name: 'Sign in to Codex CLI' })).toHaveFocus()
  })

  it('hands the focus to Copy code when the code replaces the Sign in button', async () => {
    await startSignIn()
    expect(screen.getByRole('button', { name: 'Copy code' })).toHaveFocus()
  })

  it('stops waiting when the code expires and offers a new one', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await startSignIn()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15 * 60_000)
    })
    expect(screen.getByText(/Code expired/)).toBeInTheDocument()
    expect(screen.queryByText('ABCD')).toBeNull()
    const calls = vi.mocked(api.getAccount).mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(vi.mocked(api.getAccount).mock.calls.length).toBe(calls)
    await userEvent.click(screen.getByRole('button', { name: 'New code' }))
    expect(api.startLogin).toHaveBeenCalledTimes(2)
    expect(await screen.findByText('ABCD')).toBeInTheDocument()
  })

  it('shows polling failures and clears errors on retry', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await startSignIn()
    vi.mocked(api.getAccount).mockRejectedValueOnce(new Error('codex stopped'))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000)
    })
    expect(screen.getByText("Couldn't check the Codex sign-in: codex stopped")).toBeInTheDocument()
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000)
    })
    await waitFor(() => expect(screen.queryByText("Couldn't check the Codex sign-in: codex stopped")).toBeNull())
  })

  it('clears a failed code request when trying again', async () => {
    vi.mocked(api.getAccount).mockResolvedValue(out)
    vi.mocked(api.startLogin).mockRejectedValueOnce(new Error('no network'))
    render(<AccountPanel agent="codex" />)
    await userEvent.click(await screen.findByRole('button', { name: 'Sign in to Codex CLI' }))
    expect(await screen.findByText("Couldn't start the Codex sign-in: no network")).toBeInTheDocument()
    vi.mocked(api.startLogin).mockResolvedValueOnce(challenge)
    await userEvent.click(screen.getByRole('button', { name: 'Sign in to Codex CLI' }))
    expect(await screen.findByText('ABCD')).toBeInTheDocument()
    expect(screen.queryByText("Couldn't start the Codex sign-in: no network")).toBeNull()
  })

  it('says the check failed, with a retry, instead of offering to sign in', async () => {
    vi.mocked(api.getAccount).mockRejectedValueOnce(new Error('codex stopped'))
    render(<AccountPanel agent="codex" />)
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't check the Codex account: codex stopped")
    expect(screen.queryByRole('button', { name: 'Sign in to Codex CLI' })).toBeNull()
    vi.mocked(api.getAccount).mockResolvedValueOnce({ ...out, loggedIn: true, email: 'dev@example.com' })
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText(/Signed in as dev@example.com/)).toBeInTheDocument()
  })

  it('says what failed when the sign-in cannot start', async () => {
    vi.mocked(api.getAccount).mockResolvedValue(out)
    vi.mocked(api.startLogin).mockRejectedValue(new Error('boom: database is locked'))
    render(<AccountPanel agent="codex" />)
    await userEvent.click(await screen.findByRole('button', { name: 'Sign in to Codex CLI' }))
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't start the Codex sign-in: boom: database is locked")
  })

  it('says what failed when the sign-in cannot be checked', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await startSignIn()
    vi.mocked(api.getAccount).mockRejectedValue(new Error('database is locked'))
    await vi.advanceTimersByTimeAsync(3000)
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't check the Codex sign-in: database is locked")
  })

  it('says when the code could not be copied', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(new Error('denied'))
    await startSignIn()
    await user.click(screen.getByRole('button', { name: 'Copy code' }))
    await waitFor(() => expect(lastError()).toBe('denied'))
  })
})

describe('Accounts', () => {
  beforeEach(() => {
    useCLIs.setState({ clis: [{ agent: 'claude', found: true }, { agent: 'codex', found: true }] })
  })

  it('waits for the advertised agents before checking any account', () => {
    resetCLIs()
    render(<Accounts />)
    expect(api.getAccount).not.toHaveBeenCalled()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('only checks advertised agents and hides stale failures for disabled ones', async () => {
    useCLIs.setState({ clis: [{ agent: 'native', found: true }] })
    useAccountChecks.setState({ failed: { opencode: 'agent account management is not supported' } })
    vi.mocked(api.getAccount).mockResolvedValue({ agent: 'native', loggedIn: true, authMode: 'cli' })
    render(<Accounts />)
    await screen.findByText(/Signed in with the CLI login/)
    expect(api.getAccount).toHaveBeenCalledTimes(1)
    expect(api.getAccount).toHaveBeenCalledWith('native')
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText('Claude')).toBeNull()
    expect(screen.queryByText('Codex')).toBeNull()
  })

  it('says once, with one Retry, that the accounts and quotas could not be reached', async () => {
    const loadQuotas = vi.fn(async () => {})
    useSessionStore.setState({ quotasStatus: 'error', quotas: [], loadQuotas })
    vi.mocked(api.getAccount).mockRejectedValue(new TypeError('Failed to fetch'))
    render(<Accounts />)
    const line = await screen.findByRole('alert')
    await waitFor(() => expect(line).toHaveTextContent("Couldn't reach the accounts or quotas: DSX is not reachable"))
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
    vi.mocked(api.getAccount).mockResolvedValue({ agent: 'claude', loggedIn: true, authMode: 'cli' })
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(loadQuotas).toHaveBeenCalled()
    expect(await screen.findAllByText(/Signed in with the CLI login/)).toHaveLength(2)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('checks the accounts again when live updates come back after a loss', async () => {
    useSessionStore.setState({ connection: 'online' })
    vi.mocked(api.getAccount).mockRejectedValue(new TypeError('Failed to fetch'))
    render(<Accounts />)
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't reach the accounts")
    vi.mocked(api.getAccount).mockResolvedValue({ agent: 'claude', loggedIn: true, authMode: 'cli' })
    // Connecting again without having lost the socket asks nothing.
    const asked = vi.mocked(api.getAccount).mock.calls.length
    act(() => useSessionStore.setState({ connection: 'connecting' }))
    act(() => useSessionStore.setState({ connection: 'online' }))
    expect(vi.mocked(api.getAccount).mock.calls.length).toBe(asked)
    act(() => useSessionStore.setState({ connection: 'offline' }))
    act(() => useSessionStore.setState({ connection: 'connecting' }))
    act(() => useSessionStore.setState({ connection: 'online' }))
    expect(await screen.findAllByText(/Signed in with the CLI login/)).toHaveLength(2)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('names each reason when the accounts fail differently', async () => {
    vi.mocked(api.getAccount).mockImplementation(async (agent) => {
      throw new Error(agent === 'codex' ? 'codex stopped' : 'claude stopped')
    })
    render(<Accounts />)
    const line = await screen.findByRole('alert')
    await waitFor(() => expect(line).toHaveTextContent("Couldn't reach the accounts: Claude: claude stopped; Codex: codex stopped"))
  })

  it('names the one account it could not check', async () => {
    vi.mocked(api.getAccount).mockImplementation(async (agent) => {
      if (agent === 'codex') throw new Error('codex stopped')
      return { agent, loggedIn: true, authMode: 'cli' }
    })
    render(<Accounts />)
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't check the Codex account: codex stopped")
  })


  it('shows one line per agent, each on its own', async () => {
    vi.mocked(api.getAccount).mockImplementation(async (agent) =>
      agent === 'claude' ? { agent, loggedIn: true, authMode: 'cli' } : { ...out, loggedIn: true, email: 'dev@example.com' },
    )
    render(<Accounts />)
    expect(await screen.findByText(/Signed in as dev@example.com/)).toBeInTheDocument()
    expect(await screen.findByText(/Signed in with the CLI login/)).toBeInTheDocument()
    expect(screen.getByText('Claude')).toBeInTheDocument()
    expect(screen.getByText('Codex')).toBeInTheDocument()
  })
})


it('shows native OpenCode providers and configuration without a login flow', async () => {
  vi.mocked(api.getAccount).mockResolvedValue({ agent: 'opencode', loggedIn: true, authMode: 'config', providers: ['openrouter'] })
  render(<AccountPanel agent="opencode" />)
  expect(await screen.findByText('Providers: openrouter')).toBeInTheDocument()
  expect(screen.getByText('opencode auth login')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Sign in/ })).toBeNull()
  await userEvent.click(screen.getByRole('button', { name: 'Refresh providers' }))
  expect(api.getAccount).toHaveBeenCalledTimes(2)
})

it('reports one failure when all three native accounts are unreachable', async () => {
  useCLIs.setState({ clis: [{agent:'claude',found:true},{agent:'codex',found:true},{agent:'opencode',found:true}] })
  vi.mocked(api.getAccount).mockRejectedValue(new Error('down'))
  render(<Accounts />)
  expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't reach the accounts")
  expect(screen.getAllByRole('alert')).toHaveLength(1)
})

it('offers native Codex login while showing the connected OpenRouter provider', async () => {
 vi.mocked(api.getAccount).mockResolvedValue({agent:'native',loggedIn:false,providers:['openrouter']})
 vi.mocked(api.startLogin).mockResolvedValue(challenge)
 render(<AccountPanel agent="native" />)
 expect(await screen.findByText('Providers: openrouter')).toBeInTheDocument()
 await userEvent.click(screen.getByRole('button',{name:'Connect Codex subscription to Native'}))
 expect(api.startLogin).toHaveBeenCalledWith('native')
 expect(await screen.findByText('ABCD')).toBeInTheDocument()
})

it('shows Antigravity CLI subscription status and agy login hint when signed out', async () => {
  vi.mocked(api.getAccount).mockResolvedValueOnce({ agent: 'antigravity', loggedIn: true, authMode: 'cli', plan: 'Google AI Ultra' })
  const { unmount } = render(<AccountPanel agent="antigravity" />)
  expect(await screen.findByText(/Signed in with the CLI login \(Google AI Ultra\)/)).toBeInTheDocument()
  unmount()

  vi.mocked(api.getAccount).mockResolvedValueOnce({ agent: 'antigravity', loggedIn: false, authMode: 'cli' })
  render(<AccountPanel agent="antigravity" />)
  expect(await screen.findByText('agy login')).toBeInTheDocument()
})
