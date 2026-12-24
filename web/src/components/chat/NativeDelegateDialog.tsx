import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { delegateNativeTask, type AgentKind, type Session } from '../../lib/api'
import { isAgentEnabled, useCLIs } from '../../lib/clis'
import { useIsRepo } from '../../lib/useIsRepo'
import { describeError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'

const AGENT_OPTIONS: { value: AgentKind; label: string }[] = [
  { value: 'native', label: 'Native' },
  { value: 'claude', label: 'Claude Code' },
  { value: 'codex', label: 'Codex' },
  { value: 'antigravity', label: 'Antigravity' },
  { value: 'opencode', label: 'OpenCode' },
]

export default function NativeDelegateDialog({ session, onClose }: { session: Session; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [agent, setAgent] = useState<AgentKind>('native')
  const [task, setTask] = useState('')
  const [model, setModel] = useState('')
  const [permissionMode, setPermissionMode] = useState('')
  const [worktree, setWorktree] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const repo = useIsRepo(session.cwd, !session.chatWorkspace)
  const clis = useCLIs((s) => s.clis)
  const loadModels = useSessionStore((s) => s.loadModels)
  const models = useSessionStore((s) => s.models[agent])
  const modelsError = useSessionStore((s) => s.modelsError[agent])

  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => { void loadModels(agent) }, [agent, loadModels])

  const cliAvailable = (kind: AgentKind) => {
    if (kind === 'native') return true
    const entry = clis.find((c) => c.agent === kind)
    return entry ? entry.found : true
  }
  const opencodeAllowed = session.permissionMode === 'full-access'
  const allowedModes = ['', 'read-only', ...(session.permissionMode !== 'read-only' ? ['auto'] : []),
    ...(session.permissionMode === 'safety-net' || opencodeAllowed ? ['safety-net'] : []),
    ...(opencodeAllowed ? ['full-access'] : [])]
  const effectivePermissionMode = allowedModes.includes(permissionMode) ? permissionMode : ''
  const canSubmit = !pending && !!task.trim() && (agent !== 'opencode' || opencodeAllowed)

  if (permissionMode !== effectivePermissionMode) setPermissionMode(effectivePermissionMode)

  const handleAgentChange = (next: AgentKind) => {
    setAgent(next)
    setModel('')
    if (next === 'opencode') setPermissionMode('')
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!canSubmit) return
    setPending(true)
    setError('')
    try {
      const payload = agent === 'native'
        ? { task, model, permissionMode: effectivePermissionMode, worktree }
        : { agent, task, model, permissionMode: effectivePermissionMode, worktree }
      const child = await delegateNativeTask(session.id, payload)
      const store = useSessionStore.getState()
      await store.loadSessions()
      onClose()
      await store.selectSession(child.id)
    } catch (err) {
      setError(describeError(err))
      setPending(false)
    }
  }

  return createPortal(
    <dialog ref={dialog} className="fork-dialog native-delegate" aria-label="Delegate task"
      onCancel={(event) => { if (pending) event.preventDefault(); else onClose() }}
      onClose={onClose}>
      <form onSubmit={(event) => void submit(event)}>
        <h3>Delegate task</h3>
        <label>Agent <select className="field" value={agent} disabled={pending}
          onChange={(event) => handleAgentChange(event.target.value as AgentKind)}>
          {AGENT_OPTIONS.filter((opt) => isAgentEnabled(clis, opt.value)).map((opt) => (
            <option
              key={opt.value}
              value={opt.value}
              disabled={!cliAvailable(opt.value) || (opt.value === 'opencode' && !opencodeAllowed)}
            >
              {opt.label}{!cliAvailable(opt.value) ? ' (unavailable)' : opt.value === 'opencode' && !opencodeAllowed ? ' (requires full-access)' : ''}
            </option>
          ))}
        </select></label>
        <label>Task <textarea className="field" rows={4} value={task} disabled={pending}
          onChange={(event) => setTask(event.target.value)} /></label>
        <label>Model <select className="field" value={model} disabled={pending}
          onChange={(event) => setModel(event.target.value)}>
          <option value="">{agent === 'native' ? 'Parent model' : 'Agent default'}</option>
          {models?.map((choice) => <option key={choice.id} value={choice.id}>{choice.name} · {choice.id}</option>)}
        </select></label>
        {modelsError && <p role="status">{modelsError}</p>}
        <label>Permissions <select className="field" value={effectivePermissionMode} disabled={pending || agent === 'opencode'}
          onChange={(event) => setPermissionMode(event.target.value)}>
          <option value="">Parent permissions</option>
          <option value="read-only">Read only{agent === 'claude' || agent === 'antigravity' ? ' (plan)' : ''}</option>
          {session.permissionMode !== 'read-only' && <option value="auto">Ask before changes{agent === 'claude' || agent === 'antigravity' ? ' (default)' : ''}</option>}
          {(session.permissionMode === 'safety-net' || session.permissionMode === 'full-access') && (
            <option value="safety-net">Safety Net{agent === 'claude' ? ' (acceptEdits)' : agent === 'antigravity' ? ' (accept-edits)' : agent === 'codex' ? ' (auto)' : ''}</option>
          )}
          {session.permissionMode === 'full-access' && <option value="full-access">Full access{agent === 'claude' ? ' (bypassPermissions)' : agent === 'antigravity' ? ' (full-access)' : ''}</option>}
        </select></label>
        {agent === 'opencode' && !opencodeAllowed && (
          <p role="note">OpenCode delegation requires a full-access parent session.</p>
        )}
        <label className="settings-check"><input type="checkbox" checked={worktree} disabled={pending || repo !== true}
          onChange={(event) => setWorktree(event.target.checked)} /> Create worktree</label>
        {worktree && <p>The subagent starts from the current Git commit in a separate checkout.</p>}
        {error && <p role="alert">{error}</p>}
        <div className="fork-dialog-actions">
          <button type="button" className="btn btn-ghost" disabled={pending} onClick={onClose}>Cancel</button>
          <button type="submit" className="btn btn-primary" disabled={!canSubmit}>{pending ? 'Starting…' : 'Start subagent'}</button>
        </div>
      </form>
    </dialog>, document.body,
  )
}
