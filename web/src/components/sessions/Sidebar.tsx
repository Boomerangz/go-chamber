import { useCallback, useEffect, useRef, useState } from 'react'
import { Activity, CalendarClock, ChevronDown, GitPullRequest, NotebookPen, Settings } from 'lucide-react'
import { icon } from '../icon'
import { toggleOverview } from '../../lib/overview'
import { Accounts } from '../account/AccountPanel'
import { openMultiRun, openProjectKnowledge, openScheduledTasks, openSettings } from '../shell/overlay'
import AgentAvatar from '../AgentAvatar'
import { matches } from '../chat/useMedia'
import FolderField from '../folders/FolderField'
import QuotaWidget from '../quota/QuotaWidget'
import ArchivedSessions from './ArchivedSessions'
import { SignOut } from '../shell/Shell'
import HistoryPanel from './HistoryPanel'
import { useListAnchor } from './useListAnchor'
import SessionList from './SessionList'
import { branchError, branchPreview, continuable, folderError } from '../../lib/branch'
import { cliMissingText, missingCLIs, useCLIs } from '../../lib/clis'
import { recentFolders } from '../../lib/folders'
import { usePending } from '../../lib/pending'
import { radioKey } from '../../lib/radio'
import { useIsRepo } from '../../lib/useIsRepo'
import { goneFolders, recentProjects, startFolder } from '../../lib/sessions'
import { lastAgent, lastFolder, rememberAgent, rememberFolder, sessionAgents } from '../../lib/session-start'
import { stableOrder } from '../../lib/stable-order'
import PathText from '../ui/PathText'
import { lastError } from '../../stores/notices'
import { useSessionStore } from '../../stores/session'
import './Sidebar.css'
import type { AgentKind, Session } from '../../lib/api'

const AGENTS = sessionAgents.map(([agent]) => agent)

// CHIPS is how many recent folders sit under the folder field.
const CHIPS = 4

export interface SidebarProps {
  // onCreate resolves true when the session started; existing starts the
  // worktree on the branch that is already there.
  onCreate: (agent: AgentKind, cwd: string, branch?: string, existing?: boolean) => Promise<boolean>
  sessions: Session[]
}

export default function Sidebar(props: SidebarProps) {
  // typed is what the owner chose; until then the field offers the open
  // session's folder, or the one last started in.
  const [typed, setTyped] = useState<string | null>(null)
  // A worktree session offers its repository: a worktree of a worktree isn't wanted.
  // A folder that is gone is offered from neither.
  const activeCwd = useSessionStore((s) => {
    const active = s.sessions.find((x) => x.id === s.activeId)
    const dir = active && !active.chatWorkspace && startFolder(s.sessions)(active)
    return dir && !goneFolders(s.sessions).has(dir) ? dir : undefined
  })
  const [remembered, setRemembered] = useState(lastFolder)
  const rememberedGone = useSessionStore((s) => remembered !== '' && goneFolders(s.sessions).has(remembered))
  const cwd = typed ?? activeCwd ?? (rememberedGone ? '' : remembered)
  const setCwd = setTyped
  // creatingIn is the folder whose group "+" is starting a session.
  const [creatingIn, setCreatingIn] = useState<string | null>(null)
  const [picked, setAgent] = useState<AgentKind>(lastAgent)
  // An agent whose CLI is missing can't start: the other one is chosen.
  const clis = useCLIs((s) => s.clis)
  const loadCLIs = useCLIs((s) => s.load)
  useEffect(() => void loadCLIs(), [loadCLIs])
  const noCLI = missingCLIs(clis)
  const agent = noCLI.includes(picked) ? (AGENTS.find((a) => !noCLI.includes(a)) ?? picked) : picked
  const [wantWorktree, setInWorktree] = useState(false)
  // A worktree needs a repository: a folder known not to be one can't have it.
  const repo = useIsRepo(cwd)
  const inWorktree = wantWorktree && repo !== false
  const [branch, setBranch] = useState('')
  // refused is why the server turned the branch down, until it is edited;
  // canContinue is set when the branch is there to go on with.
  const [refused, setRefused] = useState<string | null>(null)
  const [canContinue, setCanContinue] = useState(false)
  const preview = branchPreview(branch)
  // A new search reads from the top: what matches is above, not scrolled past.
  const body = useRef<HTMLDivElement>(null)
  const query = useSessionStore((s) => s.query)
  const searched = useRef(query)
  // Rows in sight stay in place while the list changes around them.
  useListAnchor(body)
  useEffect(() => {
    if (searched.current === query) return
    searched.current = query
    if (body.current) body.current.scrollTop = 0
  }, [query])
  // missing names the field a submit found empty, until it is filled.
  const [missing, setMissing] = useState<'cwd' | 'branch' | null>(null)
  // noFolder is the server saying the folder isn't there, until it is edited.
  const [noFolder, setNoFolder] = useState<string | null>(null)
  // composing unfolds the form, which otherwise folds to one line so the
  // sessions own the column.
  const [composing, setComposing] = useState(false)
  const folderInput = useRef<HTMLInputElement>(null)
  const branchInput = useRef<HTMLInputElement>(null)

  const { onCreate } = props
  const start = useCallback(
    async (agent: AgentKind, dir: string, branch?: string, existing?: boolean) => {
      const ok = await (existing ? onCreate(agent, dir, branch, true) : onCreate(agent, dir, branch))
      if (ok) {
        rememberFolder(dir)
        setRemembered(dir)
      }
      // A worktree is asked for each time: the next session starts plain.
      if (ok && branch) {
        setBranch('')
        setInWorktree(false)
        setRefused(null)
        setCanContinue(false)
      }
      // The form says a refused folder under the folder field and a refused
      // branch under its branch; anything else was a notice.
      const why = ok ? null : lastError()
      const folder = why && folderError(why)
      const name = why && branch ? branchError(why) : null
      if (folder) {
        setNoFolder(folder)
        setComposing(true)
        folderInput.current?.focus()
      } else if (name) {
        setRefused(name)
        setCanContinue(continuable(why))
        branchInput.current?.focus()
      }
      if (ok) setNoFolder(null)
      return ok
    },
    [onCreate],
  )
  const [create, creating] = usePending(start)
  const createIn = async (dir: string) => {
    setCreatingIn(dir)
    try {
      await create(agent, dir)
    } finally {
      setCreatingIn(null)
    }
  }
  // The chips keep their place while the page is open; a folder new to
  // them comes in first.
  const chips = stableOrder.by('chips', recentProjects(props.sessions, CHIPS), (c) => c.cwd)

  const submit = () => {
    if (!cwd.trim()) {
      setMissing('cwd')
      folderInput.current?.focus()
      return
    }
    if (inWorktree && (!branch.trim() || preview.error)) {
      setMissing('branch')
      branchInput.current?.focus()
      return
    }
    void create(agent, cwd.trim(), inWorktree ? branch.trim() : undefined)
  }

  // Account details stay behind one line until requested. Failed checks
  // still show outside the folded details.
  const [accountsOpen, setAccountsOpen] = useState(false)

  return (
    <aside className="sidebar panel" aria-labelledby="sidebar-heading">
      <h2 id="sidebar-heading" className="sr-only">
        Sessions
      </h2>
      <nav className="sidebar-nav" aria-label="Workspace">
        <button type="button" className="btn btn-ghost btn-xs issues-board-entry" aria-label="Open overview" onClick={toggleOverview}>
          <Activity {...icon(14)} /> Overview
        </button>
        <button type="button" className="btn btn-ghost btn-xs issues-board-entry" onClick={() => useSessionStore.getState().setPane('issues')}>
          <GitPullRequest {...icon(14)} /> Issues &amp; PRs
        </button>
        <button type="button" className="btn btn-ghost btn-xs issues-board-entry" onClick={openScheduledTasks}>
          <CalendarClock {...icon(14)} /> Scheduled tasks
        </button>
        <button type="button" className="btn btn-ghost btn-xs issues-board-entry" onClick={() => openProjectKnowledge(cwd)}>
          <NotebookPen {...icon(14)} /> Project knowledge
        </button>
      </nav>
      <form
        className="new-session"
        data-folded={!composing || undefined}
        noValidate
        onFocus={(e) => {
          if (e.target !== e.currentTarget.querySelector('.new-session-open')) setComposing(true)
        }}
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <button type="button" className="new-session-open" aria-expanded={composing} onClick={() => setComposing(!composing)}>
          <ChevronDown {...icon(14)} className="icon chevron" />
          Start a session
          <kbd aria-hidden="true">n</kbd>
        </button>
        <div className="segmented" role="radiogroup" aria-label="Agent" onKeyDown={radioKey}>
          {(clis.length ? clis.map((c) => c.agent) : AGENTS).map((a) => {
            const absent = clis.find((c) => c.agent === a && !c.found)
            return (
              <button
                key={a}
                type="button"
                role="radio"
                aria-checked={agent === a}
                tabIndex={agent === a ? 0 : -1}
                disabled={!!absent}
                title={absent ? cliMissingText(absent) : undefined}
                onClick={() => {
                  setAgent(a)
                  rememberAgent(a)
                }}
              >
                <AgentAvatar agent={a} />
                {a === 'native' ? 'Native' : a === 'claude' ? 'Claude' : a === 'opencode' ? 'OpenCode' : 'Codex'}
              </button>
            )
          })}
        </div>
        <FolderField
          label="Working directory"
          placeholder="Project folder"
          value={cwd}
          onChange={(v) => {
            setCwd(v)
            setNoFolder(null)
            if (missing === 'cwd' && v.trim()) setMissing(null)
          }}
          recent={recentFolders(props.sessions, 6)}
          invalid={missing === 'cwd' || noFolder !== null}
          describedBy={missing === 'cwd' || noFolder ? 'new-session-folder-hint' : undefined}
          inputRef={folderInput}
        />
        {(missing === 'cwd' || noFolder) && (
          <p className="field-hint" id="new-session-folder-hint" role="alert">
            {missing === 'cwd' ? 'Choose a folder first' : <FolderHint text={noFolder!} />}
          </p>
        )}
        {chips.length > 0 && (
          <div className="recent folder-chips" role="group" aria-label="Recent folders">
            {/* captioned beside the chips: a lone chip under the field must
                not read as a second field with the same path */}
            <span className="section-title" aria-hidden="true">
              Recent
            </span>
            <div className="folder-chips-list">
              {chips.map((g) => (
                <button
                  type="button"
                  key={g.cwd}
                  className="chip"
                  title={g.cwd}
                  aria-pressed={g.cwd === cwd}
                  onClick={() => {
                    setCwd(g.cwd)
                    if (missing === 'cwd') setMissing(null)
                  }}
                >
                  <span className="chip-label">{g.name}</span>
                </button>
              ))}
            </div>
          </div>
        )}
        <label className="worktree-toggle">
          <input
            type="checkbox"
            checked={inWorktree}
            disabled={repo === false}
            aria-describedby={repo === false ? 'new-session-worktree-off' : undefined}
            onChange={(e) => setInWorktree(e.target.checked)}
          />
          <span>
            In a new worktree
            {repo === false && (
              <span className="worktree-off" id="new-session-worktree-off">
                {' '}· not a git repository
              </span>
            )}
          </span>
        </label>
        {inWorktree && (
          <label className="worktree-branch">
            <span>chamber/</span>
            <input
              ref={branchInput}
              className="field"
              aria-label="Branch name"
              aria-invalid={(missing === 'branch' || refused !== null) || undefined}
              aria-describedby="new-session-branch-hint"
              placeholder="Branch name"
              value={branch}
              onChange={(e) => {
                setBranch(e.target.value)
                setRefused(null)
                setCanContinue(false)
                if (missing === 'branch' && e.target.value.trim()) setMissing(null)
              }}
            />
          </label>
        )}
        {inWorktree && <BranchHint id="new-session-branch-hint" missing={missing === 'branch'} refused={refused} preview={preview} />}
        {inWorktree && refused && canContinue && (
          <button
            type="button"
            className="act-link branch-continue"
            aria-busy={(creating && !creatingIn) || undefined}
            onClick={() => void create(agent, cwd.trim(), branch.trim(), true)}
          >
            Continue on the existing branch
          </button>
        )}
        <button type="submit" className="btn btn-primary" title="New session (n)" aria-busy={(creating && !creatingIn) || undefined}>
          {creating && !creatingIn ? 'Starting…' : 'New session'}
        </button>
        {agent === 'native' && <button type="button" className="btn btn-xs" onClick={() => openMultiRun(cwd)}>Multi-run</button>}
      </form>
      <div className="sidebar-body" ref={body} onMouseDown={(event) => {
        // On narrow screens, blurring search restores the pane bar and can
        // move a result between mouse down and up. Let its click open the chat first.
        if (event.button === 0 && matches('(max-width: 720px)') &&
          document.activeElement?.matches('.session-search input') &&
          event.target instanceof Element && event.target.closest('button.session')) {
          event.preventDefault()
        }
      }}>
        <SessionList agent={agent} creating={creating} creatingIn={creatingIn} onCreateIn={(dir) => void createIn(dir)} />
        <ArchivedSessions />
        <HistoryPanel />
      </div>
      <footer className="sidebar-footer" data-accounts={!accountsOpen ? 'folded' : undefined}>
        <QuotaWidget />
        {/* one line for both: the sessions keep the height a second row took */}
        <div className="footer-row">
          <button type="button" className="accounts-fold" aria-expanded={accountsOpen} onClick={() => setAccountsOpen(!accountsOpen)}>
            <ChevronDown {...icon(14)} className="icon chevron" />
            Accounts
          </button>
          <button type="button" className="accounts-fold settings-open" onClick={openSettings} title="Settings (,)">
            <Settings {...icon(14)} className="icon" />
            Settings
          </button>
        </div>
        <Accounts />
        <SignOut className="sidebar-signout" />
      </footer>
    </aside>
  )
}

// BranchHint says under the branch field what the name becomes, or why it
// can't be used: missing, nothing a branch can be made of, or refused.
function BranchHint({ id, missing, refused, preview }: { id: string; missing: boolean; refused: string | null; preview: ReturnType<typeof branchPreview> }) {
  const problem = refused ?? preview.error ?? (missing ? 'Name the branch' : null)
  if (problem) {
    // Typing a name that can't be used is said quietly; a refused submit alerts.
    return (
      <p className="field-hint" id={id} role={refused || missing ? 'alert' : undefined}>
        {problem}
      </p>
    )
  }
  if (!preview.branch) return null
  return (
    <p className="branch-preview" id={id}>
      {`→ ${preview.branch}${preview.note ? ` · ${preview.note}` : ''}`}
    </p>
  )
}

// FolderHint says a refused folder with its path on one line, cut at its
// start when long, rather than broken anywhere across lines.
function FolderHint({ text }: { text: string }) {
  const m = /^Folder (.+) (doesn't exist|no longer exists)$/.exec(text)
  if (!m) return <>{text}</>
  return (
    <>
      Folder <PathText path={m[1]!} /> {m[2]}
    </>
  )
}
