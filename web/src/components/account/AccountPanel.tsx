import { Check, Copy } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  clearOpenRouterCredential,
  disconnectCodexCredential,
  getAccount,
  getNativeCredentials,
  importOpenRouterCredential,
  saveOpenRouterCredential,
  startLogin,
  type AccountInfo,
  type AgentKind,
  type LoginChallenge,
  type NativeCredentialState,
} from '../../lib/api'
import { useCLIs } from '../../lib/clis'
import { usePending } from '../../lib/pending'
import { failedTo } from '../../lib/failed'
import { describeError, fail } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import { icon } from '../icon'
import { LoadFailed, LoadingLine } from '../ui/Loading'
import { followConnection, useAccountChecks } from './checks'
import NativeCodexGateway from './NativeCodexGateway'
import './AccountPanel.css'

const POLL_MS = 3000
// Device codes are short-lived; stop asking well after one could be used.
const CODE_TTL_MS = 15 * 60_000
const COPIED_MS = 1500

const agentName: Record<AgentKind, string> = { claude: 'Claude', codex: 'Codex', opencode: 'OpenCode', antigravity: 'Antigravity', native: 'Native' }

const installHint: Record<AgentKind, string> = {
  claude: 'npm install -g @anthropic-ai/claude-code',
  codex: 'npm install -g @openai/codex',
  opencode: 'npm install -g opencode-ai',
  antigravity: 'curl -fsSL https://antigravity.google/cli/install.sh | bash',
  native: '',
}

// Accounts shows each agent's login on its own line, whichever agent the
// new-session switch has chosen. Checks that failed are said once, with
// the quotas when they failed too, and one Retry asks again for all.
export function Accounts() {
  const clis = useCLIs((s) => s.clis)
  const agents = clis.map((c) => c.agent)
  const failed = useAccountChecks((s) => s.failed)
  const retryAll = useAccountChecks((s) => s.retryAll)
  const quotasDown = useSessionStore((s) => s.quotasStatus === 'error' && s.quotas.length === 0)
  const loadQuotas = useSessionStore((s) => s.loadQuotas)
  useEffect(() => followConnection(), [])
  const down = agents.filter((a) => failed[a] !== undefined)
  let line: string | null = null
  if (down.length > 0 && down.length === agents.length) {
    const reasons = new Set(down.map((a) => failed[a]))
    const reason = reasons.size === 1 ? failed[down[0]!] : down.map((a) => `${agentName[a]}: ${failed[a]}`).join('; ')
    line = failedTo(quotasDown ? 'reach the accounts or quotas' : 'reach the accounts', reason)
  }
  else if (down.length > 1) line = `Couldn't check the accounts: ${down.map((a) => `${agentName[a]}: ${failed[a]}`).join('; ')}`
  else if (down.length === 1) line = `Couldn't check the ${agentName[down[0]!]} account: ${failed[down[0]!]}${quotasDown ? ' (and the quotas)' : ''}`
  return (
    <div className="accounts">
      {line && (
        <LoadFailed
          onRetry={() => {
            retryAll()
            if (quotasDown) void loadQuotas()
          }}
        >
          {line}
        </LoadFailed>
      )}
      {agents.map((agent) => <AccountPanel key={agent} agent={agent} quietFailure />)}
    </div>
  )
}

// AccountPanel shows an agent's login state and, for Codex, the device-code
// flow. A failed check is its own line with a Retry, unless quietFailure
// leaves it to Accounts.
export default function AccountPanel({ agent, quietFailure = false }: { agent: AgentKind; quietFailure?: boolean }) {
  const setFailed = useAccountChecks((s) => s.setFailed)
  const retry = useAccountChecks((s) => s.retry)
  const [account, setAccount] = useState<AccountInfo | null>(null)
  const [checked, setChecked] = useState(false)
  // checkFailed is why the first look at the account failed.
  const [checkFailed, setCheckFailed] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [login, setLogin] = useState<LoginChallenge | null>(null)
  const [expired, setExpired] = useState(false)
  const [copied, setCopied] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // Cancelling the code hands focus back to the Sign in button it replaced.
  const refocus = useRef(false)
  const signInButton = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (!login && refocus.current) {
      refocus.current = false
      signInButton.current?.focus()
    }
  }, [login])

  useEffect(() => {
    let alive = true
    getAccount(agent)
      .then((a) => {
        if (!alive) return
        setAccount(a)
        setCheckFailed(null)
        setFailed(agent, null)
      })
      .catch((e) => {
        if (!alive) return
        setCheckFailed(describeError(e))
        setFailed(agent, describeError(e))
      })
      .finally(() => alive && setChecked(true))
    return () => {
      alive = false
    }
  }, [agent, attempt, retry, setFailed])

  // Codex finishes the device-code login on its own; poll until it does or
  // the code runs out.
  const waiting = login !== null && !account?.loggedIn
  useEffect(() => {
    if (!waiting) return
    const poll = setInterval(() => {
      getAccount(agent)
        .then((a) => {
          setAccount(a)
          setError(null)
          if (a.loggedIn) setLogin(null)
        })
        .catch((e) => setError(failedTo(`check the ${agentName[agent]} sign-in`, describeError(e))))
    }, POLL_MS)
    const expire = setTimeout(() => {
      setLogin(null)
      setExpired(true)
    }, CODE_TTL_MS)
    return () => {
      clearInterval(poll)
      clearTimeout(expire)
    }
  }, [agent, waiting])

  useEffect(() => {
    if (!copied) return
    const id = setTimeout(() => setCopied(false), COPIED_MS)
    return () => clearTimeout(id)
  }, [copied])

  const request = useCallback(async () => {
    setError(null)
    setExpired(false)
    try {
      setLogin(await startLogin(agent))
    } catch (e) {
      setError(failedTo(`start the ${agentName[agent]} sign-in`, describeError(e)))
    }
  }, [agent])
  const [signIn, requesting] = usePending(request)

  const name = agentName[agent]
  if (checked && checkFailed && !account && quietFailure) return null
  if (!checked || (checkFailed && !account)) {
    return (
      <div className="account">
        {checked ? (
          <LoadFailed
            onRetry={() => {
              setChecked(false)
              setAttempt((n) => n + 1)
            }}
          >{`Couldn't check the ${name} account: ${checkFailed}`}</LoadFailed>
        ) : (
          <LoadingLine>{`checking ${name} account…`}</LoadingLine>
        )}
      </div>
    )
  }

  const copy = () => {
    if (!login) return
    const write = navigator.clipboard?.writeText(login.userCode) ?? Promise.reject(new Error('The clipboard is not available here'))
    write.then(
      () => setCopied(true),
      (err: unknown) => fail("Couldn't copy the code", err, 'copy-code'),
    )
  }

  if (account?.cliMissing) {
    return (
      <div className="account">
        <span className="signed-in">
          <span className="account-missing">{`${name} CLI not found on PATH`}</span>
          <span className="account-hint">
            install: <code>{installHint[agent]}</code>
          </span>
        </span>
      </div>
    )
  }

  if (agent === 'opencode') return (
    <div className="account opencode-account">
      <span className="account-agent">OpenCode</span>
      <span>{account?.providers?.length ? `Providers: ${account.providers.join(', ')}` : 'No connected providers'}</span>
      <span className="account-hint">
        Configure providers with <code>opencode auth login</code> and project <code>opencode.json</code>.
        Permissions and the default agent come from OpenCode.
      </span>
      <button className="btn btn-xs" onClick={() => setAttempt((n) => n + 1)}>Refresh providers</button>
    </div>
  )

  return (
    <div className="account">
      {agent === 'native' && <span className="account-agent">Native · <span>{account?.providers?.length ? `Providers: ${account.providers.join(', ')}` : 'No connected providers'}</span></span>}
      {account?.loggedIn ? (
        <span className="signed-in">
          <span className="account-agent">{name}</span>
          {account.email
            ? ` Signed in as ${account.email} (${account.plan || account.authMode})`
            : ` Signed in with the ${account.authMode === 'cli' ? 'CLI login' : account.authMode || 'CLI login'}${account.plan ? ` (${account.plan})` : ''}`}
        </span>
      ) : agent !== 'codex' && agent !== 'native' ? (
        <span className="signed-in">
          <span className="account-agent">{name}</span>{' '}
          {agent === 'antigravity' ? <>not signed in · run <code>agy login</code></> : 'not signed in · sign in with its CLI'}
        </span>
      ) : expired ? (
        <span className="code-expired">
          Code expired ·{' '}
          <button type="button" className="btn btn-xs" aria-busy={requesting || undefined} onClick={() => void signIn()}>
            {requesting ? 'Requesting code…' : 'New code'}
          </button>
        </span>
      ) : (
        !login && (<>
          {/* the state reads as Claude's does, the way out beside it */}
          {agent === 'codex' && <span className="signed-in"><span className="account-agent">{name}</span> not signed in</span>}
          <button ref={signInButton} className="btn sign-in" aria-busy={requesting || undefined} onClick={() => void signIn()}>
            {requesting ? 'Requesting code…' : agent === 'native' ? 'Connect Codex subscription to Native' : 'Sign in to Codex CLI'}
          </button>
        </>)
      )}
      {login && (
        <div className="device-code">
          <p>
            Enter code <code>{login.userCode}</code>
            <button
              type="button"
              className="btn btn-ghost btn-icon copy-code"
              aria-label="Copy code"
              title="Copy code"
              // The code takes the place of the button that asked for it.
              autoFocus
              onClick={copy}
            >
              {copied ? <Check {...icon(14)} /> : <Copy {...icon(14)} />}
            </button>
            {copied && (
              <span className="copied" role="status">
                copied
              </span>
            )}
          </p>
          <p>
            at{' '}
            <a href={login.url} target="_blank" rel="noopener noreferrer">
              {login.url}
            </a>
          </p>
          <p className="device-code-wait">
            <span className="busy-mark" aria-hidden="true" /> waiting for sign-in
            <button type="button" className="btn btn-ghost btn-xs" 
              onClick={() => {
                refocus.current = true
                setLogin(null)
              }}
            >
              Cancel
            </button>
          </p>
        </div>
      )}
      {error && (
        <span className="error" role="alert">
          {error}
        </span>
      )}
      {agent === 'native' && (
        <NativeCredentialsControl
          refreshKey={account?.loggedIn ? 1 : 0}
          onUpdated={() =>
            void getAccount(agent)
              .then(setAccount)
              .catch((err: unknown) => setError(err instanceof Error ? err.message : 'Failed to refresh account'))
          }
        />
      )}
    </div>
  )
}

function NativeCredentialsControl({ refreshKey, onUpdated }: { refreshKey: number; onUpdated: () => void }) {
  const [state, setState] = useState<NativeCredentialState | null>(null)
  const [keyInput, setKeyInput] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    void Promise.resolve(getNativeCredentials(controller.signal)).then(
      (st) => st && !controller.signal.aborted && setState(st),
      () => {},
    )
    return () => controller.abort()
  }, [refreshKey])

  if (!state) return null

  const run = async (fn: () => Promise<NativeCredentialState>, clearKey = false) => {
    setBusy(true)
    setMsg('')
    try {
      const next = await fn()
      setState(next)
      if (clearKey) setKeyInput('')
      onUpdated()
    } catch (err) {
      setMsg(describeError(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div style={{ marginTop: '10px', paddingTop: '10px', borderTop: '1px solid var(--rule)', display: 'flex', flexDirection: 'column', gap: '8px' }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
        <span>OpenRouter API key: <strong>{state.openrouter.source}</strong></span>
        {state.openrouter.canImport && (
          <button type="button" className="btn btn-ghost btn-xs" disabled={busy} onClick={() => void run(() => importOpenRouterCredential())}>
            Import to dsx storage
          </button>
        )}
        {state.openrouter.managed && (
          <button
            type="button"
            className="btn btn-ghost btn-xs"
            disabled={busy}
            onClick={() => {
              if (!window.confirm('Clear the managed OpenRouter API key?')) return
              void run(() => clearOpenRouterCredential())
            }}
          >
            Clear managed key
          </button>
        )}
      </div>
      {!state.openrouter.managed && state.openrouter.configured && (
        <span style={{ fontSize: '12px', color: 'var(--ink-3)' }}>
          Using legacy {state.openrouter.source} key. Remove the external env/file to disable OpenRouter completely.
        </span>
      )}
      <form
        style={{ display: 'flex', gap: '6px', alignItems: 'center' }}
        onSubmit={(e) => {
          e.preventDefault()
          if (!keyInput.trim()) return
          void run(() => saveOpenRouterCredential(keyInput), true)
        }}
      >
        <input
          type="password"
          className="field field-sm"
          autoComplete="new-password"
          spellCheck={false}
          placeholder="sk-or-..."
          value={keyInput}
          disabled={busy}
          onChange={(e) => setKeyInput(e.target.value)}
        />
        <button type="submit" className="btn btn-xs" disabled={busy || !keyInput.trim()}>
          {state.openrouter.managed ? 'Replace' : 'Save'}
        </button>
      </form>
      {state.codex.configured && (
        <div>
          <button
            type="button"
            className="btn btn-ghost btn-xs"
            disabled={busy}
            onClick={() => {
              if (!window.confirm('Disconnect the Codex subscription from Native?')) return
              void run(() => disconnectCodexCredential())
            }}
          >
            Disconnect Codex subscription
          </button>
        </div>
      )}
      {state.codexGateway && <NativeCodexGateway settings={state.codexGateway} onUpdated={setState} />}
      {msg && <span className="error" role="alert">{msg}</span>}
    </div>
  )
}
