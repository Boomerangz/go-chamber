import { restoreDialogFocus } from '../../lib/dialogFocus'
import { useCapabilities } from '../../lib/clis'
import { useEffect, useId, useRef, useState } from 'react'
import { Copy, Download, GitFork, MessageSquare, MoreHorizontal, Send, ShieldOff, X } from 'lucide-react'
import AgentAvatar from '../AgentAvatar'
import ForkDialog from './ForkDialog'
import NativeDelegateDialog from './NativeDelegateDialog'
import FeedbackDialog from '../feedback/FeedbackDialog'
import { useFeedbackStore } from '../../stores/feedback'
import { ContextGauge } from './NativeContext'
import ModelPicker from '../models/ModelPicker'
import PermissionModeSelect from '../models/PermissionModeSelect'
import PresetSelect from '../models/PresetSelect'
import NativeSettingsPopover from './NativeSettingsPopover'
import EditableTitle from '../title/EditableTitle'
import PathText from '../ui/PathText'
import { icon } from '../icon'
import { exportSessionMarkdown, exportSessionURL, type AgentKind, type ApprovalReviewer, type Session, type Worktree } from '../../lib/api'
import { statusWord, type ShownStatus } from '../../lib/status'
import { isDangerousMode } from '../../lib/models'
import { sessionTitle } from '../../lib/sessions'
import { basename } from '../../lib/format'
import { usePending } from '../../lib/pending'
import { notify } from '../../stores/notices'
import { useMedia } from './useMedia'
import { useHeaderFold } from './useHeaderFold'
import { useSessionStore } from '../../stores/session'

// SessionRunControls groups the next-turn runtime selectors (model, autonomy,
// preset, approval reviewer). On desktop they sit in the composer's bottom bar
// right where the next turn is typed; on phones they stay inside the session
// details sheet so the mobile composer stays one row.
export function SessionRunControls({ session }: { session: Session }) {
  const caps = useCapabilities(session.agent)
  return (
    <>
      <span className="tool-row">
        <span className="tool-label" aria-hidden="true">
          Model
        </span>
        <ModelPicker session={session} />
      </span>
      {caps.permissionModes && <PermissionModeSelect session={session} />}
      <PresetSelect session={session} />
      <NativeSettingsPopover session={session} />
      <ApprovalReviewerSelect session={session} />
      {session.agent === 'codex' && (
        <span className="permission-timing" title="Permission and reviewer changes apply to the next turn.">
          <span className="permission-timing-short">next turn</span>
          <span className="permission-timing-full">Permission and reviewer changes apply to the next turn.</span>
        </span>
      )}
      {session.agent === 'native' && session.preset && (
        <span className="permission-timing" title="Preset changes apply from the next turn.">
          <span className="permission-timing-short">next turn</span>
          <span className="permission-timing-full">Preset changes apply from the next turn.</span>
        </span>
      )}
    </>
  )
}

// ApprovalReviewerSelect chooses who reviews Codex approval requests
// (sandbox escapes, network access) for the active session. The choice shows
// at once with a busy mark and reverts if the server refuses it.
function ApprovalReviewerSelect({ session }: { session: Session }) {
  const setReviewer = useSessionStore((s) => s.setApprovalReviewer)
  const [saving, setSaving] = useState<ApprovalReviewer | null>(null)
  const caps = useCapabilities(session.agent)
  if (!caps.approvalReviewer) return null
  const change = async (reviewer: ApprovalReviewer) => {
    setSaving(reviewer)
    try {
      await setReviewer(session.id, reviewer)
    } finally {
      setSaving(null)
    }
  }
  return (
    <label className="reviewer">
      <span className="tool-label" aria-hidden="true">
        Reviewer
      </span>
      <select
        className="field field-sm"
        aria-label="Approval reviewer"
        title="Who reviews approvals · default: as the Codex config sets it"
        aria-busy={saving !== null || undefined}
        value={saving ?? session.approvalReviewer ?? ''}
        onChange={(e) => {
          if (saving === null) void change(e.target.value as ApprovalReviewer)
        }}
      >
        <option value="" disabled>
          Default approvals
        </option>
        <option value="user">ask me to approve</option>
        <option value="auto_review">auto-review</option>
      </select>
      {saving !== null && <span className="busy-mark" aria-hidden="true" />}
    </label>
  )
}

// SessionUsage shows the session's total when the agent reports one (Codex);
// a single turn's result (Claude) is the turn's own foot, so it stays there.
function SessionUsage() {
  const usage = useSessionStore((s) => s.chat.usage)
  if (!usage) return null
  const tokens = usage.totalTokens ?? 0
  const cost = usage.costUsd
  if (!tokens && !cost) return null
  const parts = [tokens ? `${tokens.toLocaleString()} tokens` : '', cost ? `$${cost.toFixed(4)}` : ''].filter(Boolean)
  // Each part carries the " · " before it, so a narrow header drops whole
  // parts from the end (useHeaderFold) and never shows "22 tokens ·…".
  return (
    <span className="usage" aria-label="Session usage" title={parts.join(' · ')}>
      {parts.map((part, i) => (
        <span key={i} className="usage-part">
          {i > 0 ? ` · ${part}` : part}
        </span>
      ))}
    </span>
  )
}

// ChatPath shows the session folder, whole on hover, with a copy button. A
// session in a worktree reads as its repository's name with the branch
// beside it (as in the sessions list), the branch keeping its room; the copy
// is still the folder the agent runs in. A removed worktree says so.
function ChatPath({ cwd, worktree }: { cwd: string; worktree?: Worktree }) {
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(cwd)
      notify({ kind: 'info', text: 'Copied the folder path', key: 'copy-path' })
    } catch {
      notify({ kind: 'error', title: "Couldn't copy the folder path", text: 'the browser refused clipboard access', key: 'copy-path' })
    }
  }
  return (
    <span className="chat-path-line">
      {worktree ? (
        <>
          <span className="chat-path chat-repo" title={worktree.repo}>
            {basename(worktree.repo)}
          </span>
          <span
            className="session-branch"
            data-removed={worktree.removed || undefined}
            title={worktree.removed ? `Worktree removed · branch ${worktree.branch} kept` : `In a worktree on ${worktree.branch} · ${worktree.path}`}
          >
            {worktree.branch.replace(/^chamber\//, '')}
          </span>
        </>
      ) : (
        <PathText path={cwd} className="chat-path" />
      )}
      <button type="button" className="btn btn-ghost btn-icon chat-path-copy" aria-label="Copy path" title="Copy path" onClick={() => void copy()}>
        <Copy {...icon(12)} />
      </button>
    </span>
  )
}

// UnarchiveButton brings an open archived session back to the list.
function UnarchiveButton({ id }: { id: string }) {
  const unarchiveSession = useSessionStore((s) => s.unarchiveSession)
  // Success takes the button away with the tag.
  const [unarchive, busy] = usePending(() => unarchiveSession(id), { holdOnSuccess: true })
  return (
    <button type="button" className="btn btn-ghost chat-unarchive" aria-busy={busy || undefined} onClick={() => void unarchive()}>
      {busy ? 'Unarchiving…' : 'Unarchive'}
    </button>
  )
}

interface Props {
  session: Session | undefined
  // status is what the header shows (see lib/status).
  status: ShownStatus
  // unsettled: the live socket dropped, so the state shown may be stale.
  unsettled?: boolean
  // loading: the sessions list hasn't arrived, so the title isn't known yet.
  loading: boolean
  notFound: boolean
  forking: boolean
  // composerShown: true when the desktop composer holds the runtime selectors.
  composerShown?: boolean
  onFork: (agent?: AgentKind) => void
}

// ChatHeader names the open session in one clean row. Rare session actions
// (Delegate, Fork, export, Feedback) live behind the "···" menu on desktop;
// on phones the menu also holds the runtime selectors so the transcript keeps
// the screen.
const goalWord: Partial<Record<NonNullable<Session['goal']>['status'], string>> = { budgetLimited: 'out of budget', usageLimited: 'at usage limit' }

export default function ChatHeader({ session, status, unsettled, loading, notFound, forking, composerShown = true, onFork }: Props) {
  const renameSession = useSessionStore((s) => s.renameSession)
  const [open, setOpen] = useState(false)
  const phone = useMedia('(max-width: 720px)')
  const nativeSheet = phone && session?.agent === 'native'
  const toolsId = useId()
  const [forkOpen, setForkOpen] = useState(false)
  const [feedbackOpen, setFeedbackOpen] = useState(false)
  const [delegating, setDelegating] = useState<string | null>(null)
  const sessionFeedback = useFeedbackStore((s) => (session ? s.bySession[session.id]?.session : undefined))
  useEffect(() => {
    if (session?.id) {
      void useFeedbackStore.getState().load(session.id)
    }
  }, [session?.id])
  const dialogOpener = useRef<HTMLButtonElement>(null)
  const menuWrap = useRef<HTMLDivElement>(null)
  const moreBtn = useRef<HTMLButtonElement>(null)
  const closeSessionDialog = () => {
    setForkOpen(false)
    setFeedbackOpen(false)
    setDelegating(null)
    restoreDialogFocus(dialogOpener.current)
  }
  useEffect(() => {
    if (!open || phone) return
    const onDown = (event: MouseEvent) => {
      if (!menuWrap.current?.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      moreBtn.current?.focus()
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open, phone])
  const unguarded = isDangerousMode(session?.permissionMode)
  const header = useRef<HTMLElement>(null)
  const fold = useHeaderFold(header)
  const canDelegate = !!session && session.agent === 'native' && !session.parentId && !session.archivedAt && !session.folderGone
  const canFork = !!session && !!session.nativeId && !session.folderGone
  const hasWorkflowActions = !!session?.archivedAt || canDelegate || canFork
  const showHeaderApprovalsTag = unguarded && (phone || !composerShown)
  const sessionActions = session && (
    <>
      {session.archivedAt && <UnarchiveButton id={session.id} />}
      {canDelegate && (
        <button
          type="button"
          className="btn btn-ghost chat-fork"
          aria-haspopup="dialog"
          onClick={(event) => {
            dialogOpener.current = moreBtn.current ?? event.currentTarget
            setOpen(false)
            setDelegating(session.id)
          }}
        >
          <Send {...icon(13)} />
          Delegate task
        </button>
      )}
      {/* A fork starts in the session's folder: none once it's gone. */}
      {canFork && (
        <button
          disabled={forking}
          type="button"
          className="btn btn-ghost chat-fork"
          aria-busy={forking}
          aria-haspopup="dialog"
          onClick={(event) => {
            dialogOpener.current = moreBtn.current ?? event.currentTarget
            setOpen(false)
            setForkOpen(true)
          }}
        >
          <GitFork {...icon(13)} />
          {forking ? 'Forking…' : 'Fork'}
        </button>
      )}
      {!phone && hasWorkflowActions && <hr className="session-menu-sep" />}
      <button
        type="button"
        className="btn btn-ghost chat-fork"
        onClick={() => {
          setOpen(false)
          void exportSessionMarkdown(session.id)
            .then((md) => navigator.clipboard.writeText(md))
            .then(() => notify({ kind: 'info', text: 'Copied session Markdown to clipboard' }))
            .catch((err: unknown) => notify({ kind: 'error', text: err instanceof Error ? err.message : 'Export failed' }))
        }}
      >
        <Copy {...icon(13)} />
        Copy as Markdown
      </button>
      <a href={exportSessionURL(session.id, 'zip')} download className="btn btn-ghost chat-fork" onClick={() => setOpen(false)}>
        <Download {...icon(13)} />
        Download ZIP
      </a>
      <button
        type="button"
        className="btn btn-ghost chat-fork"
        aria-haspopup="dialog"
        onClick={(event) => {
          dialogOpener.current = moreBtn.current ?? event.currentTarget
          setOpen(false)
          setFeedbackOpen(true)
        }}
      >
        <MessageSquare {...icon(13)} />
        {sessionFeedback ? 'Feedback (saved)' : 'Feedback…'}
      </button>
    </>
  )
  return (
    <header ref={header} className="chat-header" data-details={open && !nativeSheet ? 'open' : undefined} data-fold={fold || undefined}>
      {session && <AgentAvatar agent={session.agent} />}
      <div className="chat-heading">
        {session ? (
          <EditableTitle heading value={sessionTitle(session)} label="session" onRename={(title) => renameSession(session.id, title)} />
        ) : loading ? (
          <div className="chat-heading-skeleton" role="status" aria-label="Loading session">
            <span className="skeleton-line" style={{ '--w': '42%' } as React.CSSProperties} />
            <span className="skeleton-line" style={{ '--w': '64%' } as React.CSSProperties} />
          </div>
        ) : (
          <h2>{notFound ? 'Session not found' : 'Session'}</h2>
        )}
        {session && <ChatPath cwd={session.cwd} worktree={session.worktree} />}
      </div>
      {session && phone && (
        <button
          ref={moreBtn}
          type="button"
          className="btn btn-ghost btn-icon chat-more"
          aria-label="Session details"
          aria-expanded={open}
          aria-controls={toolsId}
          popoverTarget={nativeSheet ? toolsId : undefined}
          onClick={nativeSheet ? undefined : () => setOpen(!open)}
        >
          <MoreHorizontal {...icon(16)} />
        </button>
      )}
      <div className="chat-meta">
        {session && (
          <span
            className={`status status-${status}${unsettled ? ' unsettled' : ''}`}
            title={unsettled ? 'May be out of date until the connection is back' : statusWord(status)}
          >
            <span className="status-word">{statusWord(status)}</span>
          </span>
        )}
        {!!session?.backgroundTasks && (
          <span className="usage">{session.backgroundTasks} background {session.backgroundTasks === 1 ? 'task' : 'tasks'}</span>
        )}
        {session?.goal && session.agent !== 'native' && (
          <span className="usage" title={[session.goal.objective, session.goal.note].filter(Boolean).join('\n\n')}>
            goal {goalWord[session.goal.status] ?? session.goal.status}
          </span>
        )}
        {showHeaderApprovalsTag && (
          <span className="no-approvals" aria-label={session?.agent === 'codex' ? 'Full access' : 'No approvals'} title={session?.agent === 'codex' ? 'Full access selected. Permission changes apply to the next Codex turn.' : "The agent won't ask before running commands or editing files"}>
            <ShieldOff {...icon(16)} className="icon no-approvals-icon" />
            <span className="no-approvals-text">{session?.agent === 'codex' ? 'full access' : 'no approvals'}</span>
          </span>
        )}
        {session?.archivedAt && <span className="archived-tag">archived</span>}
        {session?.agent === 'native' && <ContextGauge />}
        {!nativeSheet && <SessionUsage />}
        {session && !phone && (
          <div className="session-menu-wrap" ref={menuWrap}>
            <button
              ref={moreBtn}
              type="button"
              className="btn btn-ghost btn-icon chat-more"
              aria-label="Session details"
              aria-haspopup="menu"
              aria-expanded={open}
              aria-controls={toolsId}
              title="Session actions"
              onClick={() => setOpen((was) => !was)}
            >
              <MoreHorizontal {...icon(16)} />
            </button>
            <div className="chat-tools session-menu-pop" id={toolsId} hidden={!open} role="group" aria-label="Session actions">
              {!composerShown && (
                <>
                  <SessionRunControls session={session} />
                  <hr className="session-menu-sep" />
                </>
              )}
              {sessionActions}
            </div>
          </div>
        )}
        {session && phone && (
          <div className="chat-tools" id={toolsId} popover={nativeSheet ? 'auto' : undefined}
            role={nativeSheet ? 'group' : undefined} aria-label={nativeSheet ? 'Session details' : undefined}
            onToggle={nativeSheet ? (event) => setOpen(event.newState === 'open') : undefined}>
            {nativeSheet && <header className="native-details-heading">
              <EditableTitle heading value={sessionTitle(session)} label="session" onRename={(title) => renameSession(session.id, title)} />
              <button type="button" className="btn btn-ghost btn-icon" aria-label="Close session details"
                popoverTarget={toolsId} popoverTargetAction="hide"><X {...icon(16)} /></button>
            </header>}
            {nativeSheet && <ChatPath cwd={session.cwd} worktree={session.worktree} />}
            {nativeSheet && <div className="native-details-status">
              <span>{statusWord(status)}</span>
              {session.archivedAt && <span>archived</span>}
              {unguarded && <span>no approvals</span>}
              {!!session.backgroundTasks && <span>{session.backgroundTasks} background</span>}
              <SessionUsage />
            </div>}
            <SessionRunControls session={session} />
            {sessionActions}
            <button type="button" className="btn btn-ghost session-changes" onClick={() => {
              if (nativeSheet) document.getElementById(toolsId)?.hidePopover()
              else setOpen(false)
              useSessionStore.getState().setPane('files')
            }}>Files</button>
            <button type="button" className="btn btn-ghost session-changes" onClick={() => {
              if (nativeSheet) document.getElementById(toolsId)?.hidePopover()
              else setOpen(false)
              useSessionStore.getState().setPane('preview')
            }}>Preview</button>
            <button type="button" className="btn btn-ghost session-changes" onClick={() => {
              if (nativeSheet) document.getElementById(toolsId)?.hidePopover()
              else setOpen(false)
              useSessionStore.getState().setPane('trajectory')
            }}>Trajectory</button>
            {!session.chatWorkspace && <button type="button" className="btn btn-ghost session-changes" onClick={() => {
              if (nativeSheet) document.getElementById(toolsId)?.hidePopover()
              else setOpen(false)
              useSessionStore.getState().setPane('changes')
            }}>Changes</button>}
          </div>
        )}
      </div>
      {session && forkOpen && <ForkDialog key={session.id} session={session} onFork={onFork} onClose={closeSessionDialog} />}
      {session && feedbackOpen && (
        <FeedbackDialog
          sessionId={session.id}
          initialRating={sessionFeedback?.rating ?? ''}
          initialNote={sessionFeedback?.note ?? ''}
          onClose={closeSessionDialog}
        />
      )}
      {session && delegating === session.id && <NativeDelegateDialog session={session} onClose={closeSessionDialog} />}
    </header>
  )
}
