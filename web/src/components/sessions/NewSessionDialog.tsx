import { useEffect, useRef, useState, type FormEvent } from 'react'
import { getChatDefaults, type AgentKind, type ChatDefaults, type Session } from '../../lib/api'
import { branchError, branchPreview, continuable } from '../../lib/branch'
import { missingCLIs, useCLIs } from '../../lib/clis'
import { recentFolders } from '../../lib/folders'
import { usePending } from '../../lib/pending'
import { radioKey } from '../../lib/radio'
import { lastAgent, lastFolder, lastSessionDestination, rememberAgent, rememberFolder, sessionAgents, type SessionDestination } from '../../lib/session-start'
import { goneFolders, startFolder } from '../../lib/sessions'
import { useIsRepo } from '../../lib/useIsRepo'
import { clearDraft, loadDraft, saveDraft } from '../../stores/drafts'
import { useLayoutStore } from '../../stores/layout'
import { lastError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import FolderField from '../folders/FolderField'
import './Sidebar.css'

export default function NewSessionDialog({ onClose, initialDestination }: { onClose: () => void; initialDestination?: SessionDestination }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const sessions = useSessionStore((s) => s.sessions)
  const activeId = useSessionStore((s) => s.activeId)
  const clis = useCLIs((s) => s.clis)
  const loadCLIs = useCLIs((s) => s.load)
  const [destination, setDestination] = useState(() => initialDestination ?? lastSessionDestination())
  const [picked, setAgent] = useState(lastAgent)
  const [chatAgent, setChatAgent] = useState<AgentKind>()
  const [chatDefaults, setChatDefaults] = useState<ChatDefaults | null>()
  const [cwd, setCwd] = useState(() => {
    const active = sessions.find((session) => session.id === activeId && !session.chatWorkspace)
    const candidate = active ? startFolder(sessions)(active) : lastFolder()
    const gone = goneFolders(sessions)
    return gone.has(candidate) ? '' : candidate
  })
  const [message, setMessage] = useState('')
  const [wantWorktree, setWorktree] = useState(false)
  const [branch, setBranch] = useState('')
  const [error, setError] = useState('')
  const [canContinue, setCanContinue] = useState(false)
  const chat = destination === 'chat'
  const title = chat && initialDestination === 'chat' ? 'New chat' : 'New session'
  const repo = useIsRepo(cwd, !chat)
  const worktree = !chat && wantWorktree && repo !== false
  const preview = branchPreview(branch)
  const unavailable = missingCLIs(clis)
  const selected = chat ? chatAgent ?? chatDefaults?.agent : picked
  const agent = selected && unavailable.includes(selected) ? sessionAgents.find(([id]) => !unavailable.includes(id))?.[0] : selected
  const readingDefaults = chat && chatDefaults === undefined

  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => { void loadCLIs() }, [loadCLIs])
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
    setCanContinue(false)
  }

  const [start, pending] = usePending(async (existing?: boolean) => {
    if (readingDefaults) return
    resetError()
    const dir = cwd.trim()
    const name = worktree ? branch.trim() : undefined
    if (!chat && !dir) { setError('Choose a folder first'); return }
    if (worktree && (!name || preview.error)) { setError(preview.error || 'Name the branch'); return }

    const text = message.trim()
    let newSessionID: string | undefined
    const prepare = (created: Session) => {
      newSessionID = created.id
      if (text) saveDraft(created.id, text)
    }
    const store = useSessionStore.getState()
    const profile = agent ? (chatDefaults?.agent === agent ? chatDefaults : { agent, model: '', effort: '' }) : undefined
    const ok = chat ? await store.createChat(prepare, profile) : await store.createSession(agent ?? picked, dir, name, true, existing, prepare)
    if (!ok) {
      const reason = lastError()
      setError(reason || 'Could not start the session')
      setCanContinue(!!(worktree && reason && branchError(reason) && continuable(reason)))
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
      <label>Agent
        <select className="field" value={agent ?? ''} disabled={pending} onChange={(event) => {
          const next = event.target.value as AgentKind
          if (chat) setChatAgent(next || undefined)
          else setAgent(next)
          resetError()
        }}>
          {chat && !agent && <option value="">{readingDefaults ? 'Loading chat defaults…' : 'Chat defaults'}</option>}
          {sessionAgents.map(([id, name]) => <option key={id} value={id} disabled={unavailable.includes(id)}>{name}</option>)}
        </select>
      </label>
      {!chat && <>
        <FolderField label="Working directory" placeholder="Project folder" value={cwd} recent={recentFolders(sessions, 6)} disabled={pending}
          onChange={(value) => { setCwd(value); resetError() }} />
        <label className="settings-check"><input type="checkbox" checked={worktree} disabled={pending || repo === false}
          onChange={(event) => { setWorktree(event.target.checked); resetError() }} /> In a new worktree</label>
        {worktree && <label>Branch name
          <input className="field" value={branch} disabled={pending} onChange={(event) => { setBranch(event.target.value); resetError() }} />
        </label>}
      </>}
      <label>First message
        <textarea className="field" rows={4} placeholder="Optional" value={message} disabled={pending} onChange={(event) => setMessage(event.target.value)} />
      </label>
      {error && <p role="alert">{error}</p>}
      <div className="fork-dialog-actions">
        {canContinue && <button type="button" className="btn" disabled={pending} onClick={() => void start(true)}>Continue on the existing branch</button>}
        <button type="button" className="btn btn-ghost" disabled={pending} onClick={onClose}>Cancel</button>
        <button type="submit" className="btn btn-primary" disabled={pending || readingDefaults}>
          {pending ? 'Starting…' : message.trim() ? 'Send and start' : title === 'New chat' ? 'Start chat' : 'Start session'}
        </button>
      </div>
    </form>
  </dialog>
}
