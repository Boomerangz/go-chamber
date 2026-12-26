import { useEffect, useRef, useState, type FormEvent } from 'react'
import { getChatDefaults, listAgentPresets, type AgentKind, type AgentPresetEntry, type ChatDefaults, type Session } from '../../lib/api'
import { BRANCH_PREFIX, branchError, branchPreview, continuable, folderError } from '../../lib/branch'
import { cliMissingText, missingCLIs, useCLIs } from '../../lib/clis'
import { recentFolders } from '../../lib/folders'
import { useNow } from '../../lib/now'
import { usePending } from '../../lib/pending'
import { radioKey } from '../../lib/radio'
import { lastAgent, lastFolder, lastSessionDestination, rememberAgent, rememberFolder, sessionAgents, type SessionDestination } from '../../lib/session-start'
import { goneFolders, recentProjects, startFolder } from '../../lib/sessions'
import { stableOrder } from '../../lib/stable-order'
import { useIsRepo } from '../../lib/useIsRepo'
import { clearDraft, loadDraft, saveDraft } from '../../stores/drafts'
import { useLayoutStore } from '../../stores/layout'
import { lastError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import AgentAvatar from '../AgentAvatar'
import FolderField from '../folders/FolderField'
import { openMultiRun } from '../shell/overlay'
import { agentQuotaWarning } from '../quota/agentQuota'
import PathText from '../ui/PathText'
import './Sidebar.css'

export default function NewSessionDialog({ onClose, initialDestination, initialFolder }: {
  onClose: () => void
  initialDestination?: SessionDestination
  initialFolder?: string
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const folderInput = useRef<HTMLInputElement>(null)
  const branchInput = useRef<HTMLInputElement>(null)
  const sessions = useSessionStore((s) => s.sessions)
  const activeId = useSessionStore((s) => s.activeId)
  const quotas = useSessionStore((s) => s.quotas)
  const now = useNow(60_000)
  const clis = useCLIs((s) => s.clis)
  const loadCLIs = useCLIs((s) => s.load)
  const [destination, setDestination] = useState(() => initialDestination ?? lastSessionDestination())
  const [picked, setAgent] = useState(lastAgent)
  const [chatAgent, setChatAgent] = useState<AgentKind>()
  const [chatDefaults, setChatDefaults] = useState<ChatDefaults | null>()
  const [cwd, setCwd] = useState(() => {
    const active = sessions.find((session) => session.id === activeId && !session.chatWorkspace)
    const gone = goneFolders(sessions)
    return [initialFolder, active && startFolder(sessions)(active), lastFolder()].find((folder) => folder && !gone.has(folder)) ?? ''
  })
  const [message, setMessage] = useState('')
  const [presets, setPresets] = useState<AgentPresetEntry[]>([])
  const [preset, setPreset] = useState('')
  const [wantWorktree, setWorktree] = useState(false)
  const [branch, setBranch] = useState('')
  const [error, setError] = useState('')
  const [folderProblem, setFolderProblem] = useState<string | null>(null)
  const [branchProblem, setBranchProblem] = useState<string | null>(null)
  const [canContinue, setCanContinue] = useState(false)
  const chat = destination === 'chat'
  const title = chat && initialDestination === 'chat' ? 'New chat' : 'New session'
  const repo = useIsRepo(cwd, !chat)
  const worktree = !chat && wantWorktree && repo !== false
  const preview = branchPreview(branch)
  const unavailable = missingCLIs(clis)
  const agents = sessionAgents.filter(([id]) => !clis.length || clis.some((cli) => cli.agent === id))
  const selected = chat ? chatAgent ?? chatDefaults?.agent : picked
  const agent = selected && unavailable.includes(selected) ? sessionAgents.find(([id]) => !unavailable.includes(id))?.[0] : selected
  const quotaWarnings = agents.flatMap(([id, name]) => {
    if (unavailable.includes(id) || (chat && id !== agent)) return []
    const quota = quotas.find((quota) => quota.agent === id)
    const warning = quota && agentQuotaWarning(quota, new Date(now))
    return warning ? [{ id, name, ...warning }] : []
  })
  const readingDefaults = chat && chatDefaults === undefined
  const chips = stableOrder.by('chips', recentProjects(sessions, 4), (project) => project.cwd)
  const branchHint = branchProblem ?? preview.error ?? (preview.branch && `→ ${preview.branch}${preview.note ? ` · ${preview.note}` : ''}`)

  useEffect(() => {
    if (dialog.current && !dialog.current.open) dialog.current.showModal()
    if (initialFolder === '') folderInput.current?.focus()
  }, [initialFolder])
  useEffect(() => { void loadCLIs() }, [loadCLIs])
  useEffect(() => {
    if (chat || agent !== 'native') return
    const controller = new AbortController()
    const dir = cwd.trim()
    void listAgentPresets(dir ? { cwd: dir } : undefined, controller.signal).then(
      (result) => {
        if (controller.signal.aborted) return
        const entries = result.presets.filter((entry) => !(entry.builtIn && entry.id === 'default'))
        setPresets(entries)
        setPreset((current) => current && entries.some((entry) => entry.id === current) ? current : '')
      },
      () => { if (!controller.signal.aborted) setPresets([]) },
    )
    return () => controller.abort()
  }, [chat, agent, cwd])
  useEffect(() => {
    if (!chat || chatDefaults !== undefined) return
    let live = true
    void getChatDefaults().then(
      (profile) => { if (live) setChatDefaults(profile) },
      () => { if (live) setChatDefaults(null) },
    )
    return () => { live = false }
  }, [chat, chatDefaults])

  const resetError = () => {
    setError('')
    setFolderProblem(null)
    setBranchProblem(null)
    setCanContinue(false)
  }

  const [start, pending] = usePending(async (existing?: boolean) => {
    if (readingDefaults) return
    resetError()
    const dir = cwd.trim()
    const name = worktree ? branch.trim() : undefined
    if (!chat && !dir) { setFolderProblem('Choose a folder first'); return }
    if (worktree && (!name || preview.error)) { setBranchProblem(preview.error || 'Name the branch'); return }

    const text = message.trim()
    let newSessionID: string | undefined
    const prepare = (created: Session) => {
      newSessionID = created.id
      if (text) saveDraft(created.id, text)
    }
    const store = useSessionStore.getState()
    const profile = agent ? (chatDefaults?.agent === agent ? chatDefaults : { agent, model: '', effort: '' }) : undefined
    const ok = chat ? await store.createChat(prepare, profile) : await store.createSession(agent ?? picked, dir, name, true, existing, prepare, agent === 'native' && preset ? preset : undefined)
    if (!ok) {
      const reason = lastError()
      const folder = !chat && reason && folderError(reason)
      const branchIssue = worktree && reason && branchError(reason)
      if (folder) setFolderProblem(folder)
      else if (branchIssue) {
        setBranchProblem(branchIssue)
        setCanContinue(continuable(reason))
      } else setError(reason || 'Could not start the session')
      return
    }
    if (!chat) {
      rememberFolder(dir)
      rememberAgent(agent ?? picked)
    }
    useLayoutStore.getState().setMode('agents')
    const current = useSessionStore.getState()
    if (text && newSessionID && current.activeId === newSessionID && await current.send(text) && loadDraft(newSessionID) === text) {
      clearDraft(newSessionID)
    }
    onClose()
  })

  useEffect(() => {
    if (pending) return
    if (folderProblem) folderInput.current?.focus()
    else if (branchProblem) branchInput.current?.focus()
  }, [pending, folderProblem, branchProblem])

  const submit = (event: FormEvent) => {
    event.preventDefault()
    void start()
  }

  return <dialog ref={dialog} className="fork-dialog new-session-dialog" aria-label={title}
    onCancel={(event) => { event.preventDefault(); if (!pending) onClose() }}>
    <form onSubmit={submit}>
      <h3>{title}</h3>
      <div className="segmented" role="radiogroup" aria-label="Destination" onKeyDown={radioKey}>
        <button type="button" role="radio" aria-checked={!chat} tabIndex={chat ? -1 : 0} disabled={pending}
          onClick={() => { setDestination('project'); resetError() }}>Project</button>
        <button type="button" role="radio" aria-checked={chat} tabIndex={chat ? 0 : -1} disabled={pending}
          onClick={() => { setDestination('chat'); resetError() }}>Chats</button>
      </div>
      {chat ? <label>Agent
        <select className="field" value={agent ?? ''} disabled={pending}
          aria-describedby={quotaWarnings[0] ? `agent-quota-${quotaWarnings[0].id}` : undefined} onChange={(event) => {
          setChatAgent(event.target.value as AgentKind)
          resetError()
        }}>
          {!agent && <option value="">{readingDefaults ? 'Loading chat defaults…' : 'Chat defaults'}</option>}
          {sessionAgents.map(([id, name]) => <option key={id} value={id} disabled={unavailable.includes(id)}>{name}</option>)}
        </select>
      </label> : <div className="segmented session-agent-picker" role="radiogroup" aria-label="Agent" onKeyDown={radioKey}>
        {agents.map(([id, name]) => {
          const absent = clis.find((cli) => cli.agent === id && !cli.found)
          return <button key={id} type="button" role="radio" aria-checked={agent === id}
            tabIndex={agent === id ? 0 : -1} disabled={pending || !!absent} title={absent ? cliMissingText(absent) : undefined}
            aria-describedby={quotaWarnings.some((warning) => warning.id === id) ? `agent-quota-${id}` : undefined}
            onClick={() => { setAgent(id); rememberAgent(id); resetError() }}>
            <AgentAvatar agent={id} /> {name}
          </button>
        })}
      </div>}
      {quotaWarnings.length > 0 && <ul className="agent-quota-warnings">
        {quotaWarnings.map(({ id, name, text, blocked }) => <li key={id} id={`agent-quota-${id}`} data-blocked={blocked || undefined}>{name} {text}</li>)}
      </ul>}
      {!chat && agent === 'native' && presets.length > 0 && (
        <label>Agent preset
          <select className="field" value={preset} disabled={pending} onChange={(event) => { setPreset(event.target.value); resetError() }}>
            <option value="">Default</option>
            {presets.map((entry) => <option key={`${entry.scope}:${entry.id}`} value={entry.id}>{entry.name}{entry.scope === 'builtin' ? '' : ` · ${entry.scope}`}</option>)}
          </select>
        </label>
      )}
      {!chat && <>
        <FolderField label="Working directory" placeholder="Project folder" value={cwd} recent={recentFolders(sessions, 6)} disabled={pending}
          inputRef={folderInput} invalid={folderProblem !== null} describedBy={folderProblem ? 'new-session-folder-hint' : undefined}
          onChange={(value) => { setCwd(value); resetError() }} />
        {folderProblem && <p className="field-hint" id="new-session-folder-hint" role="alert"><FolderHint text={folderProblem} /></p>}
        {chips.length > 0 && <div className="folder-chips" role="group" aria-label="Recent folders">
          <span className="section-title" aria-hidden="true">Recent</span>
          <div className="folder-chips-list">
            {chips.map(({ cwd: dir, name }) => <button type="button" key={dir} className="chip" title={dir}
              aria-pressed={cwd === dir} disabled={pending} onClick={() => { setCwd(dir); resetError() }}>
              <span className="chip-label">{name}</span>
            </button>)}
          </div>
        </div>}
        <label className="worktree-toggle"><input type="checkbox" checked={worktree} disabled={pending || repo === false}
          aria-describedby={repo === false ? 'new-session-worktree-off' : undefined}
          onChange={(event) => { setWorktree(event.target.checked); resetError() }} />
          <span>In a new worktree{repo === false && <span id="new-session-worktree-off"> · not a git repository</span>}</span>
        </label>
        {worktree && <>
          <div className="worktree-branch">
            <span>{BRANCH_PREFIX}</span>
            <input ref={branchInput} className="field" value={branch} disabled={pending} aria-label="Branch name" placeholder="Branch name"
              aria-invalid={branchProblem !== null || undefined} aria-describedby={branchHint ? 'new-session-branch-hint' : undefined}
              onChange={(event) => { setBranch(event.target.value); resetError() }} />
          </div>
          {branchHint && <p id="new-session-branch-hint" className={branchProblem || preview.error ? 'field-hint' : 'branch-preview'}
            role={branchProblem ? 'alert' : undefined}>{branchHint}</p>}
        </>}
      </>}
      <label>First message
        <textarea className="field" rows={4} placeholder="Optional" value={message} disabled={pending} onChange={(event) => setMessage(event.target.value)} />
      </label>
      {error && <p role="alert">{error}</p>}
      <div className="fork-dialog-actions">
        {canContinue && <button type="button" className="btn" disabled={pending} onClick={() => void start(true)}>Continue on the existing branch</button>}
        {!chat && agent === 'native' && <button type="button" className="btn" disabled={pending} onClick={() => openMultiRun(cwd)}>Multi-run</button>}
        <button type="button" className="btn btn-ghost" disabled={pending} onClick={onClose}>Cancel</button>
        <button type="submit" className="btn btn-primary" disabled={pending || readingDefaults} aria-busy={pending || undefined}>
          {pending ? 'Starting…' : message.trim() ? 'Send and start' : title === 'New chat' ? 'Start chat' : 'New session'}
        </button>
      </div>
    </form>
  </dialog>
}

function FolderHint({ text }: { text: string }) {
  const match = /^Folder (.+) (doesn't exist|no longer exists)$/.exec(text)
  return match ? <>Folder <PathText path={match[1]!} /> {match[2]}</> : <>{text}</>
}
